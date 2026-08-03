package store

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cotuongx/internal/xiangqi"
)

func testStore(t *testing.T, mutate func(*Config)) *Store {
	t.Helper()
	cfg := DefaultConfig()
	cfg.AIBudget = 200 * time.Millisecond
	if mutate != nil {
		mutate(&cfg)
	}
	return New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

// ---------------------------------------------------------------------------
// Session ID validation — the door the stored-XSS payload used to walk through
// ---------------------------------------------------------------------------

func TestValidateID(t *testing.T) {
	valid := []string{"demo", "match-01", "a", "A_b.c-9", "session-1717171717"}
	for _, id := range valid {
		if err := ValidateID(id); err != nil {
			t.Errorf("ValidateID(%q) = %v, want nil", id, err)
		}
	}

	invalid := []string{
		"",
		"<img src=x onerror=alert(1)>",
		"../../etc/passwd",
		"has space",
		"-leading-dash",
		"quote\"inject",
		"newline\nid",
		"emoji🙂",
		"0123456789012345678901234567890123456789012345678901234567890123456789", // 70 chars
	}
	for _, id := range invalid {
		if err := ValidateID(id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("ValidateID(%q) = %v, want ErrInvalidID", id, err)
		}
	}
}

func TestCreateRejectsInvalidID(t *testing.T) {
	s := testStore(t, nil)
	if _, err := s.Create("<script>alert(1)</script>"); !errors.Is(err, ErrInvalidID) {
		t.Fatalf("got %v, want ErrInvalidID", err)
	}
	if n := s.Count(); n != 0 {
		t.Fatalf("a rejected ID created %d sessions", n)
	}
}

// ---------------------------------------------------------------------------
// Lifecycle
// ---------------------------------------------------------------------------

func TestGetMissingSession(t *testing.T) {
	s := testStore(t, nil)
	if _, err := s.Get("nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

func TestGetReturnsAnIndependentCopy(t *testing.T) {
	s := testStore(t, nil)
	if _, err := s.Create("copy"); err != nil {
		t.Fatal(err)
	}

	snapshot, err := s.Get("copy")
	if err != nil {
		t.Fatal(err)
	}
	snapshot.Pieces[0].Alive = false
	snapshot.Status = "tampered"

	fresh, err := s.Get("copy")
	if err != nil {
		t.Fatal(err)
	}
	if !fresh.Pieces[0].Alive || fresh.Status == "tampered" {
		t.Fatal("mutating a snapshot leaked into the store")
	}
}

func TestCapacityIsEnforced(t *testing.T) {
	s := testStore(t, func(c *Config) { c.MaxSessions = 2 })

	for _, id := range []string{"one", "two"} {
		if _, err := s.Create(id); err != nil {
			t.Fatalf("Create(%q): %v", id, err)
		}
	}
	if _, err := s.Create("three"); !errors.Is(err, ErrCapacity) {
		t.Fatalf("got %v, want ErrCapacity", err)
	}
	// Resetting an existing session must still work at capacity.
	if _, err := s.Create("one"); err != nil {
		t.Fatalf("resetting an existing session at capacity: %v", err)
	}
}

func TestDelete(t *testing.T) {
	s := testStore(t, nil)
	if _, err := s.Create("bye"); err != nil {
		t.Fatal(err)
	}
	if !s.Delete("bye") {
		t.Fatal("Delete reported the session was missing")
	}
	if s.Delete("bye") {
		t.Fatal("Delete reported success twice")
	}
	if _, err := s.Get("bye"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

// ---------------------------------------------------------------------------
// Eviction
// ---------------------------------------------------------------------------

func TestSweepEvictsIdleSessions(t *testing.T) {
	s := testStore(t, func(c *Config) { c.SessionTTL = time.Hour })

	clock := time.Now()
	s.now = func() time.Time { return clock }

	if _, err := s.Create("stale"); err != nil {
		t.Fatal(err)
	}
	if n := s.Sweep(); n != 0 {
		t.Fatalf("swept %d fresh sessions, want 0", n)
	}

	clock = clock.Add(2 * time.Hour)
	if n := s.Sweep(); n != 1 {
		t.Fatalf("swept %d stale sessions, want 1", n)
	}
	if s.Count() != 0 {
		t.Fatalf("%d sessions survived the sweep", s.Count())
	}
}

func TestSweepSparesWatchedSessions(t *testing.T) {
	s := testStore(t, func(c *Config) { c.SessionTTL = time.Hour })

	clock := time.Now()
	s.now = func() time.Time { return clock }
	if _, err := s.Create("watched"); err != nil {
		t.Fatal(err)
	}
	_, unsubscribe := s.Subscribe("watched")
	defer unsubscribe()

	clock = clock.Add(2 * time.Hour)
	if n := s.Sweep(); n != 0 {
		t.Fatalf("evicted %d sessions that still had a viewer attached", n)
	}
}

func TestJanitorStopsWithContext(t *testing.T) {
	s := testStore(t, func(c *Config) {
		c.SessionTTL = time.Millisecond
		c.SweepInterval = time.Millisecond
	})
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() { s.RunJanitor(ctx); close(done) }()

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("janitor did not stop when its context was cancelled")
	}
}

// ---------------------------------------------------------------------------
// Moves and the AI
// ---------------------------------------------------------------------------

func TestApplyMoveRejectsOutOfTurn(t *testing.T) {
	s := testStore(t, nil)
	if _, err := s.Create("turns"); err != nil {
		t.Fatal(err)
	}
	req := xiangqi.MoveRequest{Actor: xiangqi.ActorPlayer, From: xiangqi.Cell{X: 4, Y: 6}, To: xiangqi.Cell{X: 4, Y: 5}}
	if _, err := s.ApplyMove("turns", req); err != nil {
		t.Fatalf("first move: %v", err)
	}
	if _, err := s.ApplyMove("turns", req); err == nil {
		t.Fatal("the same player moved twice in a row")
	}
}

func TestAIMoveOnlyRunsOnItsTurn(t *testing.T) {
	s := testStore(t, func(c *Config) { c.AIBudget = 300 * time.Millisecond })
	if _, err := s.Create("ai"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.AIMove("ai"); !errors.Is(err, xiangqi.ErrNotYourTurn) {
		t.Fatalf("AI moved on the player's turn: %v", err)
	}

	if _, err := s.ApplyMove("ai", xiangqi.MoveRequest{
		From: xiangqi.Cell{X: 4, Y: 6}, To: xiangqi.Cell{X: 4, Y: 5},
	}); err != nil {
		t.Fatal(err)
	}

	game, res, err := s.AIMove("ai")
	if err != nil {
		t.Fatalf("AI move failed: %v", err)
	}
	if len(game.Moves) != 2 || game.Moves[1].Actor != xiangqi.ActorAI {
		t.Fatalf("AI move was not recorded: %+v", game.Moves)
	}
	if game.Turn != xiangqi.ActorPlayer {
		t.Fatalf("turn = %q after the AI moved, want player", game.Turn)
	}
	if res.Nodes == 0 {
		t.Fatal("search reported zero nodes")
	}
}

func TestConfigureClampsDifficulty(t *testing.T) {
	s := testStore(t, nil)
	if _, err := s.Create("cfg"); err != nil {
		t.Fatal(err)
	}

	tooHigh := 999
	game, err := s.Configure("cfg", nil, &tooHigh)
	if err != nil {
		t.Fatal(err)
	}
	if game.Difficulty != xiangqi.MaxDifficulty {
		t.Fatalf("difficulty = %d, want it clamped to %d", game.Difficulty, xiangqi.MaxDifficulty)
	}

	negative := -5
	game, err = s.Configure("cfg", nil, &negative)
	if err != nil {
		t.Fatal(err)
	}
	if game.Difficulty != 0 {
		t.Fatalf("difficulty = %d, want it clamped to 0", game.Difficulty)
	}
}

// ---------------------------------------------------------------------------
// Event fan-out
// ---------------------------------------------------------------------------

func TestSubscriberReceivesUpdates(t *testing.T) {
	s := testStore(t, nil)
	if _, err := s.Create("live"); err != nil {
		t.Fatal(err)
	}

	ch, unsubscribe := s.Subscribe("live")
	defer unsubscribe()

	if _, err := s.ApplyMove("live", xiangqi.MoveRequest{
		From: xiangqi.Cell{X: 4, Y: 6}, To: xiangqi.Cell{X: 4, Y: 5},
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case payload := <-ch:
		var env Envelope
		if err := json.Unmarshal(payload, &env); err != nil {
			t.Fatalf("broadcast is not valid JSON: %v", err)
		}
		if env.Type != "session.updated" {
			t.Fatalf("event type = %q, want session.updated", env.Type)
		}
		if len(env.Session.Moves) != 1 {
			t.Fatalf("broadcast carried %d moves, want 1", len(env.Session.Moves))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no event was delivered to the subscriber")
	}
}

func TestSlowSubscriberDoesNotBlockMoves(t *testing.T) {
	// A viewer that stops reading must not stall the board. Frames are dropped
	// instead, which is safe because each one carries the whole session.
	s := testStore(t, func(c *Config) { c.SubscriberBuffer = 1 })
	if _, err := s.Create("slow"); err != nil {
		t.Fatal(err)
	}
	_, unsubscribe := s.Subscribe("slow")
	defer unsubscribe()

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 10; i++ {
			_, _ = s.Configure("slow", nil, nil) // each call broadcasts
		}
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("broadcasting blocked on a subscriber that stopped reading")
	}
}

func TestUnsubscribeIsIdempotent(t *testing.T) {
	s := testStore(t, nil)
	if _, err := s.Create("unsub"); err != nil {
		t.Fatal(err)
	}
	_, unsubscribe := s.Subscribe("unsub")
	unsubscribe()
	unsubscribe() // must not panic on a double close
}

// ---------------------------------------------------------------------------
// Concurrency — run this package with -race
// ---------------------------------------------------------------------------

func TestConcurrentAccessIsSafe(t *testing.T) {
	s := testStore(t, func(c *Config) {
		c.MaxSessions = 64
		c.AIBudget = 50 * time.Millisecond
	})

	const workers = 16
	var wg sync.WaitGroup
	var applied atomic.Int64

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			id := "race-" + string(rune('a'+w%4))

			if _, err := s.GetOrCreate(id); err != nil {
				return
			}
			ch, unsubscribe := s.Subscribe(id)
			defer unsubscribe()
			go func() {
				for range ch { // drain
				}
			}()

			for i := 0; i < 25; i++ {
				_, _ = s.Get(id)
				s.List()
				s.Count()
				_, _ = s.LegalMoves(id, "r-s3")
				if _, err := s.ApplyMove(id, xiangqi.MoveRequest{
					From: xiangqi.Cell{X: 4, Y: 6}, To: xiangqi.Cell{X: 4, Y: 5},
				}); err == nil {
					applied.Add(1)
				}
				s.Sweep()
			}
		}(w)
	}
	wg.Wait()

	// Four session IDs, and only the first attempt on each can legally play
	// red's E4-E5 soldier push.
	if got := applied.Load(); got != 4 {
		t.Fatalf("%d moves were accepted, want exactly 4 (one per session)", got)
	}
}

func TestListIsOrderedByRecency(t *testing.T) {
	s := testStore(t, nil)
	for _, id := range []string{"first", "second", "third"} {
		if _, err := s.Create(id); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Millisecond)
	}
	// Touch the oldest so it becomes the most recent.
	if _, err := s.ApplyMove("first", xiangqi.MoveRequest{
		From: xiangqi.Cell{X: 4, Y: 6}, To: xiangqi.Cell{X: 4, Y: 5},
	}); err != nil {
		t.Fatal(err)
	}

	list := s.List()
	if len(list) != 3 {
		t.Fatalf("List returned %d sessions, want 3", len(list))
	}
	if list[0].ID != "first" {
		t.Fatalf("most recent session is %q, want \"first\"", list[0].ID)
	}
	for i := 1; i < len(list); i++ {
		if list[i].UpdatedAt.After(list[i-1].UpdatedAt) {
			t.Fatalf("List is not sorted by recency: %v", list)
		}
	}
}
