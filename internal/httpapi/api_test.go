package httpapi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cotuongx/internal/config"
	"cotuongx/internal/store"
	"cotuongx/internal/xiangqi"
)

// newTestServer wires a real store behind a real router, so these tests
// exercise routing, middleware, decoding and error mapping together.
func newTestServer(t *testing.T, mutate func(*config.Config)) *httptest.Server {
	t.Helper()

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	cfg.RateLimit = 0 // off by default; the rate-limit test enables it explicitly
	cfg.StaticDir = "../../web/static"
	if mutate != nil {
		mutate(&cfg)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	sessions := store.New(store.Config{
		MaxSessions:   cfg.MaxSessions,
		SessionTTL:    cfg.SessionTTL,
		SweepInterval: 0,
		AIBudget:      300 * time.Millisecond,
	}, log)

	api := &Server{
		Store:         sessions,
		StaticDir:     cfg.StaticDir,
		HardwareToken: cfg.HardwareToken,
		Version:       "test",
		StartedAt:     time.Now(),
	}
	srv := httptest.NewServer(api.Routes(cfg, log))
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, srv *httptest.Server, method, path string, body any, headers map[string]string) (*http.Response, []byte) {
	t.Helper()

	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequest(method, srv.URL+path, reader)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer res.Body.Close()

	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return res, raw
}

func decodeGame(t *testing.T, raw []byte) *xiangqi.Game {
	t.Helper()
	var g xiangqi.Game
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatalf("decode game: %v (body: %s)", err, truncate(raw))
	}
	return &g
}

func truncate(b []byte) string {
	if len(b) > 300 {
		return string(b[:300]) + "…"
	}
	return string(b)
}

// ---------------------------------------------------------------------------
// Routing and basics
// ---------------------------------------------------------------------------

func TestHealthAndReadiness(t *testing.T) {
	srv := newTestServer(t, nil)

	for _, path := range []string{"/healthz", "/readyz"} {
		res, raw := do(t, srv, http.MethodGet, path, nil, nil)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s = %d, want 200", path, res.StatusCode)
		}
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("%s returned invalid JSON: %v", path, err)
		}
	}
}

func TestMethodNotAllowed(t *testing.T) {
	srv := newTestServer(t, nil)
	res, _ := do(t, srv, http.MethodDelete, "/api/sessions", nil, nil)
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("DELETE /api/sessions = %d, want 405", res.StatusCode)
	}
}

func TestSecurityHeadersArePresent(t *testing.T) {
	srv := newTestServer(t, nil)
	res, _ := do(t, srv, http.MethodGet, "/healthz", nil, nil)

	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
	}
	for header, value := range want {
		if got := res.Header.Get(header); got != value {
			t.Errorf("%s = %q, want %q", header, got, value)
		}
	}
	csp := res.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-inline") {
		t.Errorf("CSP allows inline script or is missing: %q", csp)
	}
}

func TestStaticDirectoryListingIsBlocked(t *testing.T) {
	srv := newTestServer(t, nil)
	res, _ := do(t, srv, http.MethodGet, "/static/", nil, nil)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /static/ = %d, want 404 (no directory listing)", res.StatusCode)
	}

	res, _ = do(t, srv, http.MethodGet, "/static/app.js", nil, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /static/app.js = %d, want 200", res.StatusCode)
	}
}

// ---------------------------------------------------------------------------
// Session lifecycle
// ---------------------------------------------------------------------------

func TestCreateAndFetchSession(t *testing.T) {
	srv := newTestServer(t, nil)

	res, raw := do(t, srv, http.MethodPost, "/api/sessions?session_id=match-01", nil, nil)
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("create = %d (%s), want 201", res.StatusCode, truncate(raw))
	}
	game := decodeGame(t, raw)
	if game.ID != "match-01" || len(game.Pieces) != 32 {
		t.Fatalf("unexpected new session: id=%q pieces=%d", game.ID, len(game.Pieces))
	}

	res, raw = do(t, srv, http.MethodGet, "/api/sessions/match-01", nil, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("fetch = %d, want 200", res.StatusCode)
	}
	if decodeGame(t, raw).ID != "match-01" {
		t.Fatal("fetched the wrong session")
	}
}

func TestHostileSessionIDIsRejected(t *testing.T) {
	// The old server accepted this and the lobby rendered it via innerHTML.
	srv := newTestServer(t, nil)
	const payload = "<img src=x onerror=alert(1)>"

	res, _ := do(t, srv, http.MethodPost, "/api/sessions?session_id="+urlEscape(payload), nil, nil)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("create with an HTML payload = %d, want 400", res.StatusCode)
	}

	res, raw := do(t, srv, http.MethodGet, "/api/sessions", nil, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("list = %d, want 200", res.StatusCode)
	}
	if bytes.Contains(raw, []byte("onerror")) {
		t.Fatalf("the hostile ID reached the session list: %s", truncate(raw))
	}
}

func TestGetCreatesSessionOnDemand(t *testing.T) {
	srv := newTestServer(t, nil)
	res, raw := do(t, srv, http.MethodGet, "/api/sessions/brand-new", nil, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("= %d, want 200", res.StatusCode)
	}
	if decodeGame(t, raw).Status != xiangqi.StatusWaiting {
		t.Fatal("a freshly opened session should be waiting")
	}
}

func TestDeleteSession(t *testing.T) {
	srv := newTestServer(t, nil)
	do(t, srv, http.MethodPost, "/api/sessions?session_id=temp", nil, nil)

	res, _ := do(t, srv, http.MethodDelete, "/api/sessions/temp", nil, nil)
	if res.StatusCode != http.StatusNoContent {
		t.Fatalf("delete = %d, want 204", res.StatusCode)
	}
	res, _ = do(t, srv, http.MethodDelete, "/api/sessions/temp", nil, nil)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("second delete = %d, want 404", res.StatusCode)
	}
}

// ---------------------------------------------------------------------------
// Moves
// ---------------------------------------------------------------------------

func TestMoveHappyPath(t *testing.T) {
	srv := newTestServer(t, nil)
	body := xiangqi.MoveRequest{
		Actor: xiangqi.ActorPlayer,
		From:  xiangqi.Cell{X: 4, Y: 6},
		To:    xiangqi.Cell{X: 4, Y: 5},
	}
	res, raw := do(t, srv, http.MethodPost, "/api/sessions/game-1/moves", body, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("move = %d (%s), want 200", res.StatusCode, truncate(raw))
	}
	game := decodeGame(t, raw)
	if len(game.Moves) != 1 || game.Turn != xiangqi.ActorAI {
		t.Fatalf("move not applied: %d moves, turn %q", len(game.Moves), game.Turn)
	}
}

func TestMoveErrorsMapToDistinctStatusCodes(t *testing.T) {
	tests := []struct {
		name string
		body xiangqi.MoveRequest
		want int
	}{
		{
			name: "illegal geometry is 422",
			body: xiangqi.MoveRequest{Actor: xiangqi.ActorPlayer, From: xiangqi.Cell{X: 4, Y: 6}, To: xiangqi.Cell{X: 4, Y: 2}},
			want: http.StatusUnprocessableEntity,
		},
		{
			name: "moving the opponent's piece is 409",
			body: xiangqi.MoveRequest{Actor: xiangqi.ActorPlayer, From: xiangqi.Cell{X: 4, Y: 3}, To: xiangqi.Cell{X: 4, Y: 4}},
			want: http.StatusConflict,
		},
		{
			name: "moving out of turn is 409",
			body: xiangqi.MoveRequest{Actor: xiangqi.ActorAI, From: xiangqi.Cell{X: 4, Y: 3}, To: xiangqi.Cell{X: 4, Y: 4}},
			want: http.StatusConflict,
		},
		{
			name: "no piece on the source square is 404",
			body: xiangqi.MoveRequest{Actor: xiangqi.ActorPlayer, From: xiangqi.Cell{X: 4, Y: 5}, To: xiangqi.Cell{X: 4, Y: 4}},
			want: http.StatusNotFound,
		},
		{
			name: "off-board destination is 422",
			body: xiangqi.MoveRequest{Actor: xiangqi.ActorPlayer, From: xiangqi.Cell{X: 4, Y: 6}, To: xiangqi.Cell{X: 42, Y: 42}},
			want: http.StatusUnprocessableEntity,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t, nil)
			res, raw := do(t, srv, http.MethodPost, "/api/sessions/errs/moves", tc.body, nil)
			if res.StatusCode != tc.want {
				t.Fatalf("= %d, want %d (%s)", res.StatusCode, tc.want, truncate(raw))
			}
			var body map[string]string
			if err := json.Unmarshal(raw, &body); err != nil || body["error"] == "" {
				t.Fatalf("error response has no message: %s", truncate(raw))
			}
		})
	}
}

func TestMalformedBodyIsRejected(t *testing.T) {
	srv := newTestServer(t, nil)

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/sessions/bad/moves",
		strings.NewReader(`{"actor":`))
	req.Header.Set("Content-Type", "application/json")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("truncated JSON = %d, want 400", res.StatusCode)
	}
}

func TestUnknownFieldsAreRejected(t *testing.T) {
	srv := newTestServer(t, nil)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/sessions/strict/moves",
		strings.NewReader(`{"actor":"player","from":{"x":4,"y":6},"to":{"x":4,"y":5},"admin":true}`))
	req.Header.Set("Content-Type", "application/json")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown field = %d, want 400", res.StatusCode)
	}
}

func TestOversizedBodyIsRejected(t *testing.T) {
	srv := newTestServer(t, nil)
	huge := `{"note":"` + strings.Repeat("A", maxBodyBytes+1024) + `"}`

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/sessions/huge/moves", strings.NewReader(huge))
	req.Header.Set("Content-Type", "application/json")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("oversized body = %d, want 400", res.StatusCode)
	}
}

// ---------------------------------------------------------------------------
// Legal moves, AI, resign, config
// ---------------------------------------------------------------------------

func TestLegalMovesEndpoint(t *testing.T) {
	srv := newTestServer(t, nil)
	do(t, srv, http.MethodGet, "/api/sessions/legal", nil, nil)

	res, raw := do(t, srv, http.MethodGet, "/api/sessions/legal/legal-moves?piece_id=r-r1", nil, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("= %d, want 200", res.StatusCode)
	}
	var body struct {
		PieceID    string         `json:"piece_id"`
		LegalMoves []xiangqi.Cell `json:"legal_moves"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.LegalMoves) != 2 {
		t.Fatalf("red chariot has %d legal moves, want 2", len(body.LegalMoves))
	}

	res, _ = do(t, srv, http.MethodGet, "/api/sessions/legal/legal-moves", nil, nil)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("missing piece_id = %d, want 400", res.StatusCode)
	}

	// An unknown piece is not an error; it simply has no moves.
	res, raw = do(t, srv, http.MethodGet, "/api/sessions/legal/legal-moves?piece_id=nope", nil, nil)
	if res.StatusCode != http.StatusOK || !bytes.Contains(raw, []byte(`"legal_moves":[]`)) {
		t.Fatalf("unknown piece = %d %s, want 200 with an empty array", res.StatusCode, truncate(raw))
	}
}

func TestAIMoveEndpoint(t *testing.T) {
	srv := newTestServer(t, nil)

	// Not the AI's turn yet.
	res, _ := do(t, srv, http.MethodPost, "/api/sessions/ai/ai-move", nil, nil)
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("AI move on the player's turn = %d, want 409", res.StatusCode)
	}

	do(t, srv, http.MethodPost, "/api/sessions/ai/moves", xiangqi.MoveRequest{
		From: xiangqi.Cell{X: 4, Y: 6}, To: xiangqi.Cell{X: 4, Y: 5},
	}, nil)

	res, raw := do(t, srv, http.MethodPost, "/api/sessions/ai/ai-move", nil, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("AI move = %d (%s), want 200", res.StatusCode, truncate(raw))
	}
	var body struct {
		Session *xiangqi.Game `json:"session"`
		Search  struct {
			Depth int `json:"depth"`
			Nodes int `json:"nodes"`
		} `json:"search"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if len(body.Session.Moves) != 2 {
		t.Fatalf("AI move was not recorded (%d moves)", len(body.Session.Moves))
	}
	if body.Search.Nodes == 0 {
		t.Fatal("search telemetry reported zero nodes")
	}
}

func TestConfigEndpoint(t *testing.T) {
	srv := newTestServer(t, nil)
	do(t, srv, http.MethodGet, "/api/sessions/cfg", nil, nil)

	res, raw := do(t, srv, http.MethodPost, "/api/sessions/cfg/config",
		map[string]any{"difficulty": 2, "auto_ai": true}, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("= %d (%s), want 200", res.StatusCode, truncate(raw))
	}
	game := decodeGame(t, raw)
	if game.Difficulty != 2 || !game.AutoAI {
		t.Fatalf("settings not applied: difficulty=%d auto_ai=%v", game.Difficulty, game.AutoAI)
	}

	// Omitted fields must be left alone.
	res, raw = do(t, srv, http.MethodPost, "/api/sessions/cfg/config", map[string]any{"difficulty": 0}, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("= %d, want 200", res.StatusCode)
	}
	if game = decodeGame(t, raw); !game.AutoAI {
		t.Fatal("auto_ai was reset by a request that did not mention it")
	}
}

func TestResignEndpoint(t *testing.T) {
	srv := newTestServer(t, nil)
	do(t, srv, http.MethodGet, "/api/sessions/quit", nil, nil)

	res, raw := do(t, srv, http.MethodPost, "/api/sessions/quit/resign",
		map[string]string{"actor": "player"}, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("= %d (%s), want 200", res.StatusCode, truncate(raw))
	}
	if game := decodeGame(t, raw); game.Winner != xiangqi.ActorAI {
		t.Fatalf("winner = %q, want ai", game.Winner)
	}

	res, _ = do(t, srv, http.MethodPost, "/api/sessions/quit/resign",
		map[string]string{"actor": "ai"}, nil)
	if res.StatusCode != http.StatusConflict {
		t.Fatalf("resigning a finished game = %d, want 409", res.StatusCode)
	}
}

// ---------------------------------------------------------------------------
// Hardware endpoint
// ---------------------------------------------------------------------------

func TestHardwareEndpointInfersTheActor(t *testing.T) {
	srv := newTestServer(t, nil)

	// No actor field at all: the board reports the physical move only.
	res, raw := do(t, srv, http.MethodPost, "/api/sessions/board/hardware",
		map[string]any{"from": map[string]int{"x": 4, "y": 6}, "to": map[string]int{"x": 4, "y": 5}}, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("= %d (%s), want 200", res.StatusCode, truncate(raw))
	}

	var body struct {
		Session   *xiangqi.Game  `json:"session"`
		NextActor string         `json:"next_actor"`
		Path      []xiangqi.Cell `json:"path"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if body.NextActor != xiangqi.ActorAI {
		t.Fatalf("next_actor = %q, want ai", body.NextActor)
	}
	if len(body.Path) < 2 {
		t.Fatalf("path has %d waypoints, want at least 2 for the gantry", len(body.Path))
	}
	if body.Session.Moves[0].Actor != xiangqi.ActorPlayer {
		t.Fatalf("inferred actor = %q, want player", body.Session.Moves[0].Actor)
	}
}

func TestHardwareEndpointRequiresTokenWhenConfigured(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.HardwareToken = "s3cret" })
	move := map[string]any{"from": map[string]int{"x": 4, "y": 6}, "to": map[string]int{"x": 4, "y": 5}}

	res, _ := do(t, srv, http.MethodPost, "/api/sessions/board/hardware", move, nil)
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no token = %d, want 401", res.StatusCode)
	}

	res, _ = do(t, srv, http.MethodPost, "/api/sessions/board/hardware", move,
		map[string]string{"X-Board-Token": "wrong"})
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token = %d, want 401", res.StatusCode)
	}

	res, raw := do(t, srv, http.MethodPost, "/api/sessions/board/hardware", move,
		map[string]string{"X-Board-Token": "s3cret"})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("correct token = %d (%s), want 200", res.StatusCode, truncate(raw))
	}
}

// ---------------------------------------------------------------------------
// Rate limiting and SSE
// ---------------------------------------------------------------------------

func TestRateLimitOnlyThrottlesWrites(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) {
		c.RateLimit = 1
		c.RateBurst = 3
	})

	limited := false
	for i := 0; i < 12; i++ {
		res, _ := do(t, srv, http.MethodPost, "/api/sessions?session_id=rl", nil, nil)
		if res.StatusCode == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("burst of writes was never rate limited")
	}

	// Reads must stay available even once writes are being throttled.
	res, _ := do(t, srv, http.MethodGet, "/api/sessions", nil, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("read after throttling = %d, want 200", res.StatusCode)
	}
}

func TestEventStreamDeliversSnapshotAndUpdates(t *testing.T) {
	srv := newTestServer(t, nil)

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/sessions/stream/events", nil)
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer res.Body.Close()

	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}

	frames := make(chan string, 4)
	go func() {
		scanner := bufio.NewScanner(res.Body)
		for scanner.Scan() {
			if line := scanner.Text(); strings.HasPrefix(line, "data: ") {
				frames <- strings.TrimPrefix(line, "data: ")
			}
		}
	}()

	// Frame 1: the snapshot sent on connect.
	select {
	case frame := <-frames:
		var env store.Envelope
		if err := json.Unmarshal([]byte(frame), &env); err != nil {
			t.Fatalf("snapshot is not valid JSON: %v", err)
		}
		if env.Type != "session.snapshot" {
			t.Fatalf("first frame type = %q, want session.snapshot", env.Type)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no snapshot frame arrived")
	}

	// Frame 2: the update produced by a move.
	do(t, srv, http.MethodPost, "/api/sessions/stream/moves", xiangqi.MoveRequest{
		From: xiangqi.Cell{X: 4, Y: 6}, To: xiangqi.Cell{X: 4, Y: 5},
	}, nil)

	select {
	case frame := <-frames:
		var env store.Envelope
		if err := json.Unmarshal([]byte(frame), &env); err != nil {
			t.Fatalf("update is not valid JSON: %v", err)
		}
		if env.Type != "session.updated" || len(env.Session.Moves) != 1 {
			t.Fatalf("unexpected update frame: type=%q moves=%d", env.Type, len(env.Session.Moves))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the move did not reach the event stream")
	}
}

// urlEscape percent-encodes a query-parameter value.
func urlEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
			b.WriteByte(c)
			continue
		}
		b.WriteString("%")
		const hex = "0123456789ABCDEF"
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0x0f])
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Board simulator
// ---------------------------------------------------------------------------

func TestSimulatorServedWhenEnabled(t *testing.T) {
	srv := newTestServer(t, func(c *config.Config) { c.EnableSimulator = true })

	res, raw := do(t, srv, http.MethodGet, "/simulator", nil, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /simulator = %d, want 200", res.StatusCode)
	}
	if !bytes.Contains(raw, []byte("/static/simulator.js")) {
		t.Fatal("simulator page does not load its script")
	}

	for _, asset := range []string{"/static/simulator.js", "/static/simulator.css"} {
		res, _ := do(t, srv, http.MethodGet, asset, nil, nil)
		if res.StatusCode != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", asset, res.StatusCode)
		}
	}
}

func TestSimulatorAbsentWhenDisabled(t *testing.T) {
	// The simulator is a development tool. Turning it off must actually remove
	// the route, not merely hide the link to it.
	srv := newTestServer(t, func(c *config.Config) { c.EnableSimulator = false })

	res, _ := do(t, srv, http.MethodGet, "/simulator", nil, nil)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /simulator with the simulator disabled = %d, want 404", res.StatusCode)
	}
}

// TestSimulatorProtocolIsWhatHardwareCanSend pins the contract the simulator
// demonstrates: coordinates only, no actor and no piece_id, because reed
// switches cannot tell pieces apart and the board does not know which seat is
// which.
func TestSimulatorProtocolIsWhatHardwareCanSend(t *testing.T) {
	srv := newTestServer(t, nil)

	body := map[string]any{
		"from": map[string]int{"x": 4, "y": 6},
		"to":   map[string]int{"x": 4, "y": 5},
		"note": "sensor-confirmed move",
	}
	res, raw := do(t, srv, http.MethodPost, "/api/sessions/sim/hardware", body, nil)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("= %d (%s), want 200", res.StatusCode, truncate(raw))
	}

	var parsed struct {
		Session   *xiangqi.Game  `json:"session"`
		NextActor string         `json:"next_actor"`
		Path      []xiangqi.Cell `json:"path"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("decode: %v", err)
	}

	// Everything the firmware needs to act on must be in this one response:
	// which LED to light, and where to drive the gantry.
	if parsed.NextActor == "" {
		t.Error("response carries no next_actor, so the board cannot light an LED")
	}
	if len(parsed.Path) < 2 {
		t.Errorf("path has %d waypoints, want at least start and end", len(parsed.Path))
	}
	if parsed.Path[0] != (xiangqi.Cell{X: 4, Y: 6}) {
		t.Errorf("path starts at %v, want the origin square", parsed.Path[0])
	}
	if parsed.Path[len(parsed.Path)-1] != (xiangqi.Cell{X: 4, Y: 5}) {
		t.Errorf("path ends at %v, want the destination square", parsed.Path[len(parsed.Path)-1])
	}
	if parsed.Session.Moves[0].Actor != xiangqi.ActorPlayer {
		t.Errorf("actor = %q, want it inferred as player", parsed.Session.Moves[0].Actor)
	}
}
