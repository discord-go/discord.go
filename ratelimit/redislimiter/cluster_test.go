package redislimiter

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/discord-go/discord.go/ratelimit"
)

type testCluster struct {
	ports     []int
	processes []*exec.Cmd
	cli       string
	eval      func(int) EvalFunc
}

// startTestCluster starts isolated loopback-only Redis nodes. Each EVAL uses
// redis-cli's cluster routing. No existing Redis service or cluster is modified.
func startTestCluster(t *testing.T, replicas int) *testCluster {
	t.Helper()
	server, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("redis-server is not installed")
	}
	cli, err := exec.LookPath("redis-cli")
	if err != nil {
		t.Skip("redis-cli is not installed")
	}

	// Redis Cluster uses a second TCP port, 10000 above the client port.
	// Reserve both ports for all nodes until immediately before startup.
	type pair struct {
		port        int
		client, bus net.Listener
	}
	var reserved []pair
	defer func() {
		for _, p := range reserved {
			_ = p.client.Close()
			_ = p.bus.Close()
		}
	}()
	count := 3 * (replicas + 1)
	for attempts := 0; len(reserved) < count && attempts < 200; attempts++ {
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		port := listener.Addr().(*net.TCPAddr).Port
		if port > 55535 {
			listener.Close()
			continue
		}
		bus, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port+10000)))
		if err != nil {
			listener.Close()
			continue
		}
		reserved = append(reserved, pair{port: port, client: listener, bus: bus})
	}
	if len(reserved) != count {
		t.Fatal("unable to reserve Redis Cluster ports")
	}
	root := t.TempDir()
	var processes []*exec.Cmd
	t.Cleanup(func() {
		for _, cmd := range processes {
			_ = cmd.Process.Kill()
		}
		for _, cmd := range processes {
			_ = cmd.Wait()
		}
	})
	for i, p := range reserved {
		dir := filepath.Join(root, strconv.Itoa(i))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		_ = p.client.Close()
		_ = p.bus.Close()
		cmd := exec.Command(server,
			"--bind", "127.0.0.1", "--port", strconv.Itoa(p.port),
			"--protected-mode", "yes", "--save", "", "--appendonly", "no",
			"--cluster-enabled", "yes", "--cluster-node-timeout", "1000", "--repl-diskless-sync-delay", "0",
			"--cluster-config-file", filepath.Join(dir, "nodes.conf"),
			"--dir", dir, "--logfile", filepath.Join(dir, "redis.log"))
		if err := cmd.Start(); err != nil {
			t.Fatalf("start Redis node %d: %v", i, err)
		}
		processes = append(processes, cmd)
		deadline := time.Now().Add(8 * time.Second)
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			out, err := exec.CommandContext(ctx, cli, "-h", "127.0.0.1", "-p", strconv.Itoa(p.port), "--raw", "INFO", "server").Output()
			cancel()
			ready := false
			if err == nil {
				for _, line := range strings.Split(string(out), "\n") {
					if strings.TrimSpace(line) == fmt.Sprintf("process_id:%d", cmd.Process.Pid) {
						ready = true
						break
					}
				}
			}
			if ready {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("Redis node %d did not start", i)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	args := []string{"--cluster", "create"}
	for _, p := range reserved {
		args = append(args, net.JoinHostPort("127.0.0.1", strconv.Itoa(p.port)))
	}
	args = append(args, "--cluster-replicas", strconv.Itoa(replicas), "--cluster-yes")
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, cli, args...).CombinedOutput(); err != nil {
		t.Fatalf("create isolated Redis Cluster: %v: %s", err, out)
	}
	// Slot assignment can finish before every node reports a healthy cluster.
	for i, p := range reserved {
		deadline := time.Now().Add(15 * time.Second)
		for {
			out, err := exec.CommandContext(ctx, cli, "-h", "127.0.0.1", "-p", strconv.Itoa(p.port), "CLUSTER", "INFO").Output()
			if err == nil && strings.Contains(string(out), "cluster_state:ok") {
				break
			}
			if time.Now().After(deadline) || ctx.Err() != nil {
				t.Fatalf("Redis Cluster node %d did not become healthy: %v", i, err)
			}
			time.Sleep(50 * time.Millisecond)
		}
	}
	eval := func(node int) EvalFunc {
		return func(ctx context.Context, script string, keys []string, args ...any) (any, error) {
			argv := []string{"-h", "127.0.0.1", "-p", strconv.Itoa(reserved[node].port), "-c", "-e", "--json", "EVAL", script, strconv.Itoa(len(keys))}
			argv = append(argv, keys...)
			for _, arg := range args {
				argv = append(argv, fmt.Sprint(arg))
			}
			out, err := exec.CommandContext(ctx, cli, argv...).CombinedOutput()
			if err != nil {
				return nil, fmt.Errorf("redis-cli: %w: %s", err, out)
			}
			var value any
			decoder := json.NewDecoder(bytes.NewReader(out))
			decoder.UseNumber()
			if err := decoder.Decode(&value); err != nil {
				return nil, err
			}
			if array, ok := value.([]any); ok {
				for i, v := range array {
					if n, ok := v.(json.Number); ok {
						array[i], _ = n.Int64()
					}
				}
			}
			return value, nil
		}
	}
	ports := make([]int, len(reserved))
	for i, p := range reserved {
		ports[i] = p.port
	}
	return &testCluster{ports: ports, processes: processes, cli: cli, eval: eval}
}

func TestRedisClusterCoordinatesWorkersAcrossNodes(t *testing.T) {
	eval := startTestCluster(t, 0).eval
	a, err := New(eval(0), Options{Namespace: "cluster-test"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(eval(1), Options{Namespace: "cluster-test"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/channels/123/messages"
	first, err := a.AcquireRoute(requestContext(t), "GET", path)
	if err != nil {
		t.Fatal(err)
	}
	defer first()
	blocked, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	if release, err := b.AcquireRoute(blocked, "GET", path); err == nil {
		release()
		t.Fatal("second node admitted an overlapping discovery request")
	} else if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error while waiting: %v", err)
	}
	if err := a.UpdateRouteContext(context.Background(), "GET", path, ratelimit.Info{Bucket: "shared", Remaining: 1, ResetAfter: 10 * time.Second}); err != nil {
		t.Fatal(err)
	}
	first()
	second, err := b.AcquireRoute(requestContext(t), "GET", path)
	if err != nil {
		t.Fatal(err)
	}
	second()
	blocked2, cancel2 := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel2()
	if release, err := a.AcquireRoute(blocked2, "GET", path); err == nil {
		release()
		t.Fatal("cluster admitted more requests than the shared bucket permits")
	} else if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error while waiting for shared bucket: %v", err)
	}

	oldPath, newPath := "/channels/555/messages", "/channels/555/pins"
	for _, update := range []struct {
		limiter *Limiter
		path    string
		info    ratelimit.Info
	}{
		{a, oldPath, ratelimit.Info{Bucket: "old", Remaining: 0, ResetAfter: 10 * time.Second}},
		{b, newPath, ratelimit.Info{Bucket: "new", Remaining: 3, ResetAfter: 10 * time.Second}},
		{a, oldPath, ratelimit.Info{Bucket: "new", Remaining: 2, ResetAfter: 10 * time.Second}},
	} {
		if err := update.limiter.UpdateRouteContext(context.Background(), "GET", update.path, update.info); err != nil {
			t.Fatal(err)
		}
	}
	blocked3, cancel3 := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel3()
	if release, err := b.AcquireRoute(blocked3, "GET", newPath); err == nil {
		release()
		t.Fatal("cluster lost the cooldown when the bucket changed")
	} else if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unexpected error while waiting for migrated cooldown: %v", err)
	}
}

// clusterSlotPair resolves the slot owner and its replica to local node
// indexes. A healthy cluster can still have a partial view of replica roles.
func clusterSlotPair(nodesText string, ports []int, slot int) (int, int) {
	type node struct {
		id, primary string
		index       int
		master      bool
		slots       []string
	}
	var nodes []node
	for _, line := range strings.Split(nodesText, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 8 {
			continue
		}
		address := strings.SplitN(strings.SplitN(fields[1], ",", 2)[0], "@", 2)[0]
		_, portText, err := net.SplitHostPort(address)
		if err != nil {
			continue
		}
		port, _ := strconv.Atoi(portText)
		index := -1
		for i, candidate := range ports {
			if candidate == port {
				index = i
			}
		}
		if index >= 0 {
			nodes = append(nodes, node{id: fields[0], primary: fields[3], index: index, master: strings.Contains(fields[2], "master"), slots: fields[8:]})
		}
	}
	owner := node{index: -1}
	for _, n := range nodes {
		if !n.master {
			continue
		}
		for _, span := range n.slots {
			bounds := strings.SplitN(span, "-", 2)
			start, err := strconv.Atoi(bounds[0])
			if err != nil {
				continue
			}
			end := start
			if len(bounds) == 2 {
				end, _ = strconv.Atoi(bounds[1])
			}
			if slot >= start && slot <= end {
				owner = n
			}
		}
	}
	if owner.index < 0 {
		return -1, -1
	}
	for _, n := range nodes {
		if !n.master && n.primary == owner.id {
			return owner.index, n.index
		}
	}
	return owner.index, -1
}

func TestClusterSlotPair(t *testing.T) {
	const primary = "a 127.0.0.1:7000@17000 myself,master - 0 0 1 connected 0-5460\n"
	const replica = "b 127.0.0.1:7001@17001 slave a 0 0 1 connected\n"
	ports := []int{7000, 7001}
	if owner, peer := clusterSlotPair(primary, ports, 42); owner != 0 || peer != -1 {
		t.Fatalf("partial topology: got (%d, %d), want (0, -1)", owner, peer)
	}
	if owner, peer := clusterSlotPair(replica+primary, ports, 42); owner != 0 || peer != 1 {
		t.Fatalf("complete topology: got (%d, %d), want (0, 1)", owner, peer)
	}
	if owner, peer := clusterSlotPair(replica+primary, ports, 6000); owner != -1 || peer != -1 {
		t.Fatalf("unknown slot: got (%d, %d), want (-1, -1)", owner, peer)
	}
}

func TestRedisClusterAutomaticFailoverPreservesReplicatedCooldown(t *testing.T) {
	cluster := startTestCluster(t, 1)
	client, err := New(cluster.eval(0), Options{Namespace: "cluster-failover"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/channels/123/messages"
	if err := client.UpdateRouteContext(context.Background(), "GET", path, ratelimit.Info{Bucket: "bucket", Remaining: 0, ResetAfter: 2 * time.Minute}); err != nil {
		t.Fatal(err)
	}
	command := func(node int, args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		argv := append([]string{"-h", "127.0.0.1", "-p", strconv.Itoa(cluster.ports[node]), "--raw"}, args...)
		out, err := exec.CommandContext(ctx, cluster.cli, argv...).CombinedOutput()
		return string(out), err
	}
	slotText, err := command(0, "CLUSTER", "KEYSLOT", client.keys[0])
	if err != nil {
		t.Fatal(err)
	}
	slot, err := strconv.Atoi(strings.TrimSpace(slotText))
	if err != nil {
		t.Fatal(err)
	}
	// CLUSTER INFO can report ok before CLUSTER NODES has learned which
	// replica follows the slot owner. Wait for that mapping before testing lag.
	deadline := time.Now().Add(15 * time.Second)
	var owner, replica int
	for {
		nodesText, err := command(0, "CLUSTER", "NODES")
		if err != nil {
			t.Fatal(err)
		}
		owner, replica = clusterSlotPair(nodesText, cluster.ports, slot)
		if replica >= 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing owner or replica for slot %d: %s", slot, nodesText)
		}
		time.Sleep(50 * time.Millisecond)
	}
	infoValue := func(info, key string) string {
		for _, line := range strings.Split(info, "\n") {
			if name, value, ok := strings.Cut(strings.TrimSpace(line), ":"); ok && name == key {
				return value
			}
		}
		return ""
	}
	primaryInfo, err := command(owner, "INFO", "replication")
	if err != nil {
		t.Fatal(err)
	}
	targetOffset, err := strconv.ParseInt(infoValue(primaryInfo, "master_repl_offset"), 10, 64)
	if err != nil {
		t.Fatalf("primary replication offset: %v", err)
	}
	deadline = time.Now().Add(15 * time.Second)
	for {
		info, err := command(replica, "INFO", "replication")
		offset, _ := strconv.ParseInt(infoValue(info, "slave_repl_offset"), 10, 64)
		if err == nil && infoValue(info, "master_link_status") == "up" && offset >= targetOffset {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("replica did not catch up with the cooldown update")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := cluster.processes[owner].Process.Kill(); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(30 * time.Second)
	for {
		info, e1 := command(replica, "INFO", "replication")
		state, e2 := command(replica, "CLUSTER", "INFO")
		if e1 == nil && e2 == nil && infoValue(info, "role") == "master" && strings.Contains(state, "cluster_state:ok") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("replica was not automatically promoted")
		}
		time.Sleep(100 * time.Millisecond)
	}
	worker, err := New(cluster.eval(replica), Options{Namespace: "cluster-failover"})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	if release, err := worker.AcquireRoute(ctx, "GET", path); !errors.Is(err, context.DeadlineExceeded) {
		if release != nil {
			release()
		}
		t.Fatalf("failover lost the replicated cooldown: %v", err)
	}
}
