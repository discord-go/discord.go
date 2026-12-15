package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/discord-go/discord.go/intents"
)

func TestShardManager_ReadySessionAndResumeReconnect(t *testing.T) {
	sm := NewShardManager("token", 1, intents.Guilds)
	sm.shardDelay = 0
	sm.SetGatewayURL("wss://gateway.example")

	first := newTestGatewayConn(
		testHelloPayload(),
		testReadyPayload("shard-session", "wss://resume.shard.example", 7),
	)
	first.afterErr = errors.New("drop")
	second := newTestGatewayConn(testHelloPayload())
	second.blockAfter = true

	var mu sync.Mutex
	var urls []string
	calls := 0
	sm.SetConnectionURLFactory(func(url string, _ ShardID) (Connection, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		urls = append(urls, url)
		switch calls {
		case 1:
			return first, nil
		case 2:
			return second, nil
		default:
			return nil, errors.New("no more connections")
		}
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sm.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	waitForGatewayCondition(t, func() bool {
		return second.hasWriteOp(OpcodeResume)
	}, "shard did not send RESUME after reconnecting")

	client := sm.Shard(0)
	if client == nil {
		t.Fatal("shard 0 is not available")
	}
	session := client.getSession()
	if session == nil {
		t.Fatal("shard client has no session after READY")
	}
	if got := session.SessionID(); got != "shard-session" {
		t.Errorf("session ID = %q, want shard-session", got)
	}
	if got := session.ResumeURL(); got != "wss://resume.shard.example/?encoding=json&v=10" {
		t.Errorf("resume URL = %q, want the READY resume URL with gateway query", got)
	}
	if got := session.Sequence(); got != 7 {
		t.Errorf("sequence = %d, want 7", got)
	}

	mu.Lock()
	recordedURLs := append([]string(nil), urls...)
	mu.Unlock()
	if len(recordedURLs) < 2 {
		t.Fatalf("connection URL factory calls = %d, want at least 2", len(recordedURLs))
	}
	if recordedURLs[0] != "wss://gateway.example" {
		t.Errorf("initial URL = %q, want gateway URL", recordedURLs[0])
	}
	if recordedURLs[1] != "wss://resume.shard.example/?encoding=json&v=10" {
		t.Errorf("reconnect URL = %q, want READY resume URL with gateway query", recordedURLs[1])
	}

	cancel()
	_ = second.Close()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shutdownCancel()
	if err := sm.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func TestShardManager_StartRejectsNilConnection(t *testing.T) {
	t.Run("connection factory", func(t *testing.T) {
		sm := NewShardManager("token", 1, intents.Guilds)
		sm.SetConnectionFactory(func(ShardID) (Connection, error) {
			return nil, nil
		})
		if err := sm.Start(context.Background()); err == nil {
			t.Fatal("Start accepted a nil connection")
		}
	})

	t.Run("URL factory", func(t *testing.T) {
		sm := NewShardManager("token", 1, intents.Guilds)
		sm.SetConnectionURLFactory(func(string, ShardID) (Connection, error) {
			return nil, nil
		})
		if err := sm.Start(context.Background()); err == nil {
			t.Fatal("Start accepted a nil connection")
		}
	})
}

func TestShardManager_StartDoesNotHoldLockAcrossConnectionCreation(t *testing.T) {
	sm := NewShardManager("token", 1, intents.Guilds)
	sm.shardDelay = 0

	entered := make(chan struct{})
	release := make(chan struct{})
	sm.SetConnectionFactory(func(ShardID) (Connection, error) {
		close(entered)
		<-release
		return newTestGatewayConn(), nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startDone := make(chan error, 1)
	go func() { startDone <- sm.Start(ctx) }()

	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("connection factory was not called")
	}

	broadcastCtx, broadcastCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer broadcastCancel()
	if err := sm.Broadcast(broadcastCtx, GatewayPayload{Op: OpcodeHeartbeat}); err != nil {
		t.Fatalf("Broadcast blocked while Start was creating a connection: %v", err)
	}

	close(release)
	select {
	case err := <-startDone:
		if err != nil {
			t.Fatalf("Start: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Start did not finish")
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shutdownCancel()
	if err := sm.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func TestShardManager_StartSeedsIdentifyTracker(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bot token" {
			http.Error(w, "missing authorization", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"url":"wss://gateway.example","shards":1,"session_start_limit":{"total":1000,"remaining":0,"reset_after":3600000,"max_concurrency":1}}`)
	}))
	defer server.Close()

	sm := NewShardManager("token", 0, intents.Guilds)
	sm.shardDelay = 0
	sm.gatewayBotURL = server.URL
	sm.SetGatewayURL("wss://gateway.example")
	sm.SetConnectionFactory(func(ShardID) (Connection, error) {
		conn := newTestGatewayConn()
		conn.blockAfter = true
		return conn, nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := sm.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if got := sm.NumShards(); got != 1 {
		t.Errorf("NumShards = %d, want 1 from gateway/bot response", got)
	}
	if err := sm.identifyTracker.Wait(context.Background()); !errors.Is(err, ErrIdentifyRateLimit) {
		t.Fatalf("tracker Wait = %v, want ErrIdentifyRateLimit from seeded session_start_limit", err)
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer shutdownCancel()
	if err := sm.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}
