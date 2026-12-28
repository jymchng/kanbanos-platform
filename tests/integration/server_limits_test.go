package integration

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/infrastructure/storage"
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
	"github.com/kanbanos/platform/internal/transport/limits"
	mcpserver "github.com/kanbanos/platform/internal/transport/mcp"
	"github.com/kanbanos/platform/internal/transport/websocket"
)

// limitRig serves the real API and MCP handlers.
type limitRig struct {
	ctx         context.Context
	store       *postgres.Store
	api, mcp    http.Handler
	agentEvents *appagentevents.Service
	messages    *appagentmsg.Service
	taskID      string
}

func newLimitRig(t *testing.T, opts ...postgres.Option) *limitRig {
	t.Helper()
	ctx, store := requireDatabase(t, opts...)
	_, ids := fixtureBoard(t, ctx, store, 1)
	blobs, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	identities := appidentity.NewService(postgres.NewIdentityRepo(store), policies)
	repo := postgres.NewTaskRepo(store)
	tasks := apptask.NewService(repo, nil, nil, policies, postgres.NewOutboxPublisher(store), store, nil,
		apptask.WithBlobStore(blobs), apptask.WithAttachmentStore(repo))
	r := &limitRig{
		ctx: ctx, store: store, taskID: ids[0],
		agentEvents: appagentevents.NewService(postgres.NewAgentEventRepo(store), policies),
		messages: appagentmsg.NewService(postgres.NewAgentMessageRepo(store), policies, tasks, authSecret,
			appagentmsg.Options{Limits: noLimits}),
	}
	hub := websocket.NewHub(quietLogger(), authSecret, identities, store, policies)
	r.api = httpserver.NewServer(httpserver.Config{AuthSecret: authSecret, TransferTimeout: time.Minute}, httpserver.ServerDeps{
		Logger: quietLogger(), Tasks: tasks, Identities: identities, Policies: policies, Store: store, Hub: hub,
		AgentEvents: r.agentEvents, AgentMessages: r.messages,
		Notifications: appnotification.NewService(postgres.NewNotificationRepo(store), policies),
	}).Handler()
	work := mcpserver.Tool{Name: "work", InputSchema: map[string]any{"type": "object"},
		Handler: func(context.Context, json.RawMessage) (any, error) { return map[string]any{}, nil }}
	r.mcp = mcpserver.NewServer(mcpserver.Deps{Secret: authSecret, Identities: identities,
		Tools: append(mcpserver.BuildTools(mcpserver.ToolDeps{Messages: r.messages}), work)}).StreamableHTTPHandler()
	return r
}

// serve starts a handler behind the given limits and returns its address.
func serve(t *testing.T, cfg limits.Config, handler http.Handler) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := cfg.Server("", handler)
	go func() { _ = srv.Serve(listener) }()
	t.Cleanup(func() { _ = srv.Close() })
	return listener.Addr().String()
}

func adminToken(t *testing.T, claims map[string]any) string {
	t.Helper()
	all := map[string]any{authx.ClaimSub: seedAdminID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human"}
	for k, v := range claims {
		all[k] = v
	}
	token, err := authx.IssueToken([]byte(authSecret), all, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

// closedByServer reports whether the server ends a connection on which the
// client has sent only the given bytes.
func closedByServer(t *testing.T, addr, sent string) bool {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, sent); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	_, err = io.Copy(io.Discard, conn)
	netErr, ok := err.(net.Error)
	return !ok || !netErr.Timeout()
}

func TestServerDropsStalledClients(t *testing.T) {
	r := newLimitRig(t)
	cfg := limits.Config{ReadHeader: 500 * time.Millisecond, Read: time.Second, Write: 30 * time.Second, Idle: time.Second}
	api, mcp := serve(t, cfg, r.api), serve(t, cfg, r.mcp)
	auth := "Authorization: Bearer " + adminToken(t, nil) + "\r\n"
	for _, tc := range []struct{ name, addr, sent string }{
		{"headers never finish", api, "GET /api/v1/health HTTP/1.1\r\nHost: x\r\n"},
		{"body never finishes", api, "POST /api/v1/agent/messages HTTP/1.1\r\nHost: x\r\n" + auth + "Content-Length: 100\r\n\r\n{"},
		{"MCP body never finishes", mcp, "POST /mcp HTTP/1.1\r\nHost: x\r\n" + auth + "Content-Length: 100\r\n\r\n{"},
		{"idle after a request", api, "GET /api/v1/health HTTP/1.1\r\nHost: x\r\n\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if !closedByServer(t, tc.addr, tc.sent) {
				t.Error("the connection is still open after 15 s")
			}
		})
	}
}

// Every long-lived route has to work for longer than the server's timeouts.
func TestLongLivedRoutesOutliveTheTimeouts(t *testing.T) {
	const limit, outlive = 2 * time.Second, 5 * time.Second
	r := newLimitRig(t)
	cfg := limits.Config{ReadHeader: time.Minute, Read: limit, Write: limit, Idle: time.Minute}
	api, mcp := serve(t, cfg, r.api), serve(t, cfg, r.mcp)
	direct := httptest.NewServer(r.mcp)
	t.Cleanup(direct.Close)
	token := adminToken(t, nil)
	asAdmin := appctx.WithIdentity(r.ctx, appctx.IdentityContext{ID: seedAdminID, TenantID: seedTenantID, Type: appctx.ActorHuman})

	do := func(t *testing.T, method, url string, body io.Reader, header map[string]string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(r.ctx, method, url, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		for k, v := range header {
			req.Header.Set(k, v)
		}
		// A small receive buffer, so that a slow download really blocks the server.
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DisableCompression: true,
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				conn, err := (&net.Dialer{}).DialContext(ctx, network, addr)
				if err == nil {
					_ = conn.(*net.TCPConn).SetReadBuffer(256 << 10)
				}
				return conn, err
			}}}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}
	// stream opens a stream, lets it outlive the timeouts, triggers an event
	// and waits for it.
	stream := func(t *testing.T, url string, header map[string]string, want string, trigger func()) {
		t.Helper()
		resp := do(t, http.MethodGet, url, nil, header)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status %d", resp.StatusCode)
		}
		time.Sleep(outlive)
		trigger()
		lines := bufio.NewScanner(resp.Body)
		lines.Buffer(nil, 1<<20)
		for lines.Scan() {
			if strings.Contains(lines.Text(), want) {
				return
			}
		}
		t.Fatalf("the stream ended without %q: %v", want, lines.Err())
	}
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Run("GET /inbox/stream", func(t *testing.T) {
		t.Parallel()
		notification := id.NewID()
		t.Cleanup(func() {
			_, _ = r.store.Exec(context.Background(), `DELETE FROM notifications WHERE id=$1`, notification)
		})
		stream(t, "http://"+api+"/api/v1/inbox/stream", nil, notification, func() {
			mustExec(r.ctx, t, r.store, `INSERT INTO notifications (id, tenant_id, recipient_id, channel, type, title, body, resource_type, resource_id, read, created_at)
				VALUES ($1,$2,$3,'in_app','task.assigned','limits','','task',$4,false,now())`, notification, seedTenantID, seedAdminID, r.taskID)
		})
	})

	t.Run("GET /agent/events/stream", func(t *testing.T) {
		t.Parallel()
		sub, err := r.agentEvents.Create(asAdmin, seedTenantID, appagentevents.CreateInput{EventTypes: []string{"test.limits"}})
		must(t, err)
		t.Cleanup(func() {
			_, _ = r.store.Exec(context.Background(), `DELETE FROM agent_event_subscriptions WHERE id=$1`, sub.ID)
		})
		evt := devent.New(seedTenantID, "test.limits", "task", r.taskID, "system", "system", json.RawMessage(`{}`))
		stream(t, "http://"+api+"/api/v1/agent/events/stream?subscription_id="+sub.ID, nil, evt.ID, func() {
			must(t, postgres.NewOutboxPublisher(r.store).Publish(r.ctx, evt))
			evt.Seq = scalar[int64](r.ctx, t, r.store, `SELECT seq FROM domain_events WHERE id=$1`, evt.ID)
			_, err := postgres.NewAgentEventRepo(r.store).FanOut(r.ctx, evt)
			must(t, err)
		})
	})

	t.Run("GET /agent/messages/stream", func(t *testing.T) {
		t.Parallel()
		marker := id.NewID()
		stream(t, "http://"+api+"/api/v1/agent/messages/stream", nil, marker, func() {
			_, err := r.messages.Send(asAdmin, appagentmsg.SendInput{
				To: appagentmsg.Target{IdentityID: seedAdminID}, Kind: "event", Body: json.RawMessage(`"` + marker + `"`)})
			must(t, err)
		})
	})

	// The cursor lies beyond every message, so these polls wait their full time.
	const never = 1 << 52
	t.Run("GET /agent/messages", func(t *testing.T) {
		t.Parallel()
		resp := do(t, http.MethodGet, fmt.Sprintf("http://%s/api/v1/agent/messages?wait_seconds=5&cursor=%d", api, never), nil, nil)
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "next_cursor") {
			t.Fatalf("status %d, %v: %s", resp.StatusCode, err, body)
		}
	})

	t.Run("POST /mcp", func(t *testing.T) {
		t.Parallel()
		call := fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"receive_agent_messages","arguments":{"wait_seconds":5,"cursor":%d}}}`, never)
		resp := do(t, http.MethodPost, "http://"+mcp, strings.NewReader(call), nil)
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "next_cursor") {
			t.Fatalf("status %d, %v: %s", resp.StatusCode, err, body)
		}
	})

	t.Run("GET /mcp", func(t *testing.T) {
		t.Parallel()
		resp := do(t, http.MethodPost, direct.URL, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`), nil)
		header := map[string]string{"Mcp-Session-Id": resp.Header.Get("Mcp-Session-Id"), "Accept": "text/event-stream"}
		_ = do(t, http.MethodPost, direct.URL, strings.NewReader(`{"jsonrpc":"2.0","method":"notifications/initialized"}`), header)
		stream(t, "http://"+mcp, header, "completed work", func() {
			_ = do(t, http.MethodPost, direct.URL, strings.NewReader(
				`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"work","arguments":{},"_meta":{"progressToken":"p"}}}`), header)
		})
	})

	t.Run("GET /ws", func(t *testing.T) {
		t.Parallel()
		conn, _, err := gorilla.DefaultDialer.DialContext(r.ctx, "ws://"+api+"/api/v1/ws?token="+token, nil)
		must(t, err)
		defer func() { _ = conn.Close() }()
		time.Sleep(outlive)
		must(t, conn.WriteJSON(map[string]string{"type": "ping"}))
		_ = conn.SetReadDeadline(time.Now().Add(30 * time.Second))
		for {
			var reply struct{ Type string }
			must(t, conn.ReadJSON(&reply))
			if reply.Type == "pong" {
				return
			}
		}
	})

	t.Run("slow attachment upload and download", func(t *testing.T) {
		t.Parallel()
		// More than the socket buffers hold, so that both sides have to wait.
		data := append([]byte("\x89PNG\r\n\x1a\n"+id.NewID()), make([]byte, 9<<20)...)
		var form bytes.Buffer
		parts := multipart.NewWriter(&form)
		file, err := parts.CreateFormFile("file", "slow.png")
		must(t, err)
		_, _ = file.Write(data)
		must(t, parts.Close())
		raw := form.Bytes()
		slow, feed := io.Pipe()
		go func() {
			_, _ = feed.Write(raw[:1000])
			time.Sleep(outlive)
			_, _ = feed.Write(raw[1000:])
			_ = feed.Close()
		}()
		resp := do(t, http.MethodPost, "http://"+api+"/api/v1/tasks/"+r.taskID+"/attachments", slow,
			map[string]string{"Content-Type": parts.FormDataContentType()})
		var created struct{ Data struct{ ID string } }
		if err := json.NewDecoder(resp.Body).Decode(&created); err != nil || resp.StatusCode != http.StatusCreated {
			t.Fatalf("upload: status %d, %v", resp.StatusCode, err)
		}
		resp = do(t, http.MethodGet, "http://"+api+"/api/v1/attachments/"+created.Data.ID+"/content", nil, nil)
		time.Sleep(outlive)
		got, err := io.ReadAll(resp.Body)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("download: %d of %d bytes, %v", len(got), len(data), err)
		}
	})
}

// holdPool takes every connection of the pool until release is called.
func holdPool(t *testing.T, r *limitRig, conns int) (release func()) {
	t.Helper()
	held, done := make(chan struct{}), make(chan struct{})
	var holders sync.WaitGroup
	for range conns {
		holders.Go(func() {
			if err := r.store.InTx(r.ctx, func(context.Context) error { held <- struct{}{}; <-done; return nil }); err != nil {
				t.Errorf("hold a connection: %v", err)
			}
		})
	}
	for range conns {
		<-held
	}
	var once sync.Once
	release = func() { once.Do(func() { close(done); holders.Wait() }) }
	t.Cleanup(release)
	return release
}

func TestExhaustedPoolAnswers503(t *testing.T) {
	const conns = 2
	r := newLimitRig(t, func(cfg *pgxpool.Config) { cfg.MaxConns, cfg.MinConns = conns, 0 })
	credential := id.NewID()
	mustExec(r.ctx, t, r.store, `INSERT INTO credentials (id, tenant_id, identity_id, type, name, prefix, secret_hash)
		VALUES ($1::uuid,$2,$3,'agent_token','limits',$1::text,'x')`, credential, seedTenantID, seedAdminID)
	t.Cleanup(func() { _, _ = r.store.Exec(context.Background(), `DELETE FROM credentials WHERE id=$1`, credential) })
	r.store.LimitWait(300 * time.Millisecond)
	api, mcp := httptest.NewServer(r.api), httptest.NewServer(r.mcp)
	t.Cleanup(api.Close)
	t.Cleanup(mcp.Close)

	plain, bound := adminToken(t, nil), adminToken(t, map[string]any{authx.ClaimCred: credential})
	request := func(method, url, token string) (int, string, string, error) {
		ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, method, url, strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, "", "", err
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header.Get("Retry-After"), string(body), err
	}
	task := api.URL + "/api/v1/tasks/" + r.taskID

	release := holdPool(t, r, conns)
	for _, tc := range []struct{ name, method, url, token string }{
		{"read", http.MethodGet, task, plain},
		{"token bound to a credential", http.MethodGet, task, bound},
		{"websocket", http.MethodGet, api.URL + "/api/v1/ws?token=" + bound, bound},
		{"permission check", http.MethodGet, api.URL + "/api/v1/agent/messages", plain},
		{"MCP", http.MethodPost, mcp.URL, bound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, retryAfter, body, err := request(tc.method, tc.url, tc.token)
			if err != nil {
				t.Fatalf("no answer: %v", err)
			}
			if status != http.StatusServiceUnavailable || retryAfter == "" || !strings.Contains(body, "unavailable") {
				t.Errorf("status %d, Retry-After %q, body %s; want 503 with a hint", status, retryAfter, body)
			}
		})
	}
	if r.store.PoolStat().AcquireTimeouts() == 0 {
		t.Error("the timeouts were not counted")
	}
	release()
	if status, _, body, err := request(http.MethodGet, api.URL+"/api/v1/me", bound); err != nil || status != http.StatusOK {
		t.Errorf("after the shortage: status %d, %v, %s", status, err, body)
	}
}

// A worker whose connections are all in use leaves events for later. That is no
// failure of the event: it is never set aside, and it takes effect once.
func TestWorkerKeepsEventsWhenThePoolIsExhausted(t *testing.T) {
	r := newLimitRig(t)
	mustExec(r.ctx, t, r.store, `UPDATE domain_events SET published_at=now() WHERE published_at IS NULL`)
	assignmentWebhook(r.ctx, t, r.store)
	bin := buildWorker(r.ctx, t)
	t.Setenv("DB_MAX_CONNS", "1")
	t.Setenv("DB_ACQUIRE_TIMEOUT", "300ms")

	// The worker's delivery job waits for this lock and so keeps the worker's
	// only connection.
	holder, err := pgx.Connect(r.ctx, databaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Close(context.Background()) }()
	if _, err := holder.Exec(r.ctx, `BEGIN; LOCK TABLE webhook_deliveries IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	log := &syncBuffer{}
	cmd := exec.CommandContext(r.ctx, bin)
	cmd.Env = append(os.Environ(), "DATABASE_URL="+databaseURL(t), "METRICS_ADDR=off",
		"STORAGE_GC_ENABLED=false", "WORKER_POLL_INTERVAL=200ms")
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("worker log:\n%s", log.String())
		}
	})
	waitFor(t, 30*time.Second, "the worker's connection to be in use", func() bool {
		return scalar[bool](r.ctx, t, r.store, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
			WHERE datname=current_database() AND wait_event_type='Lock' AND query ILIKE '%webhook_deliveries%')`)
	})
	evt := assignment(r.ctx, t, r.store, r.taskID, "exhausted", seedHumanID)
	// More often than an event may fail before it is set aside.
	seen := strings.Count(log.String(), "consume batch failed")
	waitFor(t, 30*time.Second, "the worker to give up waiting for a connection", func() bool {
		return strings.Count(log.String(), "consume batch failed") >= seen+5
	})
	if scalar[bool](r.ctx, t, r.store, `SELECT published_at IS NOT NULL FROM domain_events WHERE id=$1`, evt.ID) {
		t.Error("the event was marked as handled without a connection")
	}
	if _, err := holder.Exec(r.ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	waitConsumed(r.ctx, t, r.store, evt)
	if strings.Contains(log.String(), "handling an event failed") {
		t.Error("the shortage was counted as a failure of the event")
	}
	for what, n := range map[string]int{
		"notifications":      scalar[int](r.ctx, t, r.store, `SELECT count(*)::int FROM notifications WHERE resource_id=$1 AND type='task.assigned'`, r.taskID),
		"webhook deliveries": scalar[int](r.ctx, t, r.store, `SELECT count(*)::int FROM webhook_deliveries WHERE event_id=$1`, evt.ID),
	} {
		if n != 1 {
			t.Errorf("%s = %d, want 1", what, n)
		}
	}
}

// syncBuffer is a log that can be read while the process writes it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
