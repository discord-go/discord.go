package redislimiter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/discord-go/discord.go/ratelimit"
)

// TestRedisReplicatedFailover verifies a controlled promotion after confirming
// the relevant writes reached the replica. It does not simulate lost writes,
// Sentinel elections, Redis Cluster failover, or a network partition.
func TestRedisReplicatedFailover(t *testing.T) {
	server, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server is not installed")
	}
	cli, err := exec.LookPath("redis-cli")
	if err != nil {
		t.Skip("redis-cli is not installed")
	}
	command := func(ctx context.Context, port int, args ...string) ([]byte, error) {
		argv := append([]string{"-h", "127.0.0.1", "-p", strconv.Itoa(port), "--raw"}, args...)
		return exec.CommandContext(ctx, cli, argv...).CombinedOutput()
	}
	start := func(extra ...string) (int, *exec.Cmd) {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		if err := listener.Close(); err != nil {
			t.Fatal(err)
		}
		args := []string{"--bind", "127.0.0.1", "--port", strconv.Itoa(port), "--protected-mode", "yes", "--dir", t.TempDir(), "--save", "", "--appendonly", "no", "--repl-diskless-sync-delay", "0"}
		cmd := exec.Command(server, append(args, extra...)...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			out, err := command(ctx, port, "INFO", "server")
			cancel()
			if err == nil {
				for _, line := range strings.Split(string(out), "\n") {
					if strings.TrimSpace(line) == fmt.Sprintf("process_id:%d", cmd.Process.Pid) {
						return port, cmd
					}
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("isolated Redis server did not start")
		return 0, nil
	}
	primary, primaryProcess := start()
	replica, _ := start("--replicaof", "127.0.0.1", strconv.Itoa(primary))
	var target atomic.Int32
	target.Store(int32(primary))
	eval := func(ctx context.Context, script string, keys []string, args ...any) (any, error) {
		argv := []string{"-h", "127.0.0.1", "-p", strconv.Itoa(int(target.Load())), "-e", "--json", "EVAL", script, strconv.Itoa(len(keys))}
		argv = append(argv, keys...)
		for _, arg := range args {
			argv = append(argv, fmt.Sprint(arg))
		}
		out, err := exec.CommandContext(ctx, cli, argv...).CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("redis-cli: %w: %s", err, out)
		}
		var value any
		dec := json.NewDecoder(bytes.NewReader(out))
		dec.UseNumber()
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		if values, ok := value.([]any); ok {
			for i, v := range values {
				if n, ok := v.(json.Number); ok {
					if parsed, err := n.Int64(); err == nil {
						values[i] = parsed
					}
				}
			}
		}
		return value, nil
	}
	routeLimiter, err := New(eval, Options{Namespace: "replicated-route"})
	if err != nil {
		t.Fatal(err)
	}
	globalLimiter, err := New(eval, Options{Namespace: "replicated-global"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/channels/123/messages"
	if err := routeLimiter.UpdateRouteContext(context.Background(), "GET", path, ratelimit.Info{Bucket: "bucket", Remaining: 0, ResetAfter: 15 * time.Second}); err != nil {
		t.Fatal(err)
	}
	if err := globalLimiter.UpdateRouteContext(context.Background(), "GET", path, ratelimit.Info{Global: true, ResetAfter: 15 * time.Second}); err != nil {
		t.Fatal(err)
	}
	bucketID := "b:" + digest("bucket\x00"+majorResource(path))
	deadline := time.Now().Add(10 * time.Second)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		mapping, e1 := command(ctx, replica, "HGET", routeLimiter.keys[1], routeID("GET", path))
		remaining, e2 := command(ctx, replica, "HGET", routeLimiter.keys[2], bucketID+":n")
		globalReset, e3 := command(ctx, replica, "HGET", globalLimiter.keys[0], "reset")
		cancel()
		if e1 == nil && e2 == nil && e3 == nil && strings.TrimSpace(string(mapping)) == bucketID && strings.TrimSpace(string(remaining)) == "0" && strings.TrimSpace(string(globalReset)) != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("replica did not receive the limiter state")
		}
		time.Sleep(30 * time.Millisecond)
	}
	if err := primaryProcess.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	if release, err := routeLimiter.AcquireRoute(ctx, "GET", path); err == nil {
		release()
		cancel()
		t.Fatal("backend outage admitted a request")
	}
	cancel()
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	if out, err := command(ctx, replica, "REPLICAOF", "NO", "ONE"); err != nil || strings.TrimSpace(string(out)) != "OK" {
		cancel()
		t.Fatalf("promote replica: %s %v", out, err)
	}
	cancel()
	target.Store(int32(replica))
	for _, test := range []struct {
		limiter *Limiter
		path    string
	}{{routeLimiter, path}, {globalLimiter, "/guilds/456"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		release, err := test.limiter.AcquireRoute(ctx, "GET", test.path)
		cancel()
		if !errors.Is(err, context.DeadlineExceeded) {
			if release != nil {
				release()
			}
			t.Fatalf("promoted replica did not preserve cooldown: %v", err)
		}
	}
}
