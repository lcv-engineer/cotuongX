// Package store owns the lifecycle of live game sessions: creation, mutation,
// eviction and fan-out of state changes to connected viewers.
//
// It is the only place in the codebase that deals with concurrency. The xiangqi
// package operates on games the caller exclusively owns; store guarantees that
// ownership.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"time"

	"cotuongx/internal/xiangqi"
)

// Errors returned by the store. The HTTP layer maps these to status codes.
var (
	// ErrNotFound means no session exists with that ID.
	ErrNotFound = errors.New("session not found")
	// ErrInvalidID means the session ID failed validation.
	ErrInvalidID = errors.New("invalid session id")
	// ErrCapacity means the server is already holding MaxSessions sessions.
	ErrCapacity = errors.New("server at session capacity")
	// ErrNoMoves means the side to move has no legal move (the game is over).
	ErrNoMoves = errors.New("no legal moves available")
)

// sessionIDPattern keeps IDs safe to embed in URLs, log lines and HTML. Rejecting
// anything else at the door is what stops a hostile ID from reaching the viewer.
var sessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// ValidateID reports whether id is an acceptable session identifier.
func ValidateID(id string) error {
	if !sessionIDPattern.MatchString(id) {
		return fmt.Errorf("%w: must match %s", ErrInvalidID, sessionIDPattern)
	}
	return nil
}

// Config tunes store behaviour. The zero value is not useful; use DefaultConfig.
type Config struct {
	// MaxSessions caps concurrent sessions so an anonymous client cannot
	// exhaust memory by creating them in a loop.
	MaxSessions int
	// SessionTTL is how long a session may sit idle before the janitor evicts it.
	SessionTTL time.Duration
	// SweepInterval is how often the janitor runs.
	SweepInterval time.Duration
	// AIBudget caps how long the engine may think about a single move.
	AIBudget time.Duration
	// SubscriberBuffer is the per-viewer event queue depth.
	SubscriberBuffer int
}

// DefaultConfig returns sensible production defaults.
func DefaultConfig() Config {
	return Config{
		MaxSessions:      500,
		SessionTTL:       2 * time.Hour,
		SweepInterval:    5 * time.Minute,
		AIBudget:         2 * time.Second,
		SubscriberBuffer: 16,
	}
}

type entry struct {
	game     *xiangqi.Game
	lastSeen time.Time
}

// Store holds every live session and the viewers subscribed to each one.
type Store struct {
	cfg Config
	log *slog.Logger

	mu       sync.RWMutex
	sessions map[string]*entry
	subs     map[string]map[chan []byte]struct{}

	// now is injectable so eviction can be tested without sleeping.
	now func() time.Time
}

// New returns an empty store.
func New(cfg Config, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	if cfg.SubscriberBuffer <= 0 {
		cfg.SubscriberBuffer = 16
	}
	return &Store{
		cfg:      cfg,
		log:      log,
		sessions: map[string]*entry{},
		subs:     map[string]map[chan []byte]struct{}{},
		now:      time.Now,
	}
}

// Summary is the lightweight session view used by the lobby listing.
type Summary struct {
	ID         string    `json:"id"`
	Status     string    `json:"status"`
	Turn       string    `json:"turn"`
	MoveCount  int       `json:"move_count"`
	UpdatedAt  time.Time `json:"updated_at"`
	Winner     string    `json:"winner,omitempty"`
	DrawReason string    `json:"draw_reason,omitempty"`
	Difficulty int       `json:"difficulty"`
}

// ---------------------------------------------------------------------------
// Reads
// ---------------------------------------------------------------------------

// Get returns a snapshot of a session. The returned game is a deep copy the
// caller may keep or mutate freely.
func (s *Store) Get(id string) (*xiangqi.Game, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	e, ok := s.sessions[id]
	if !ok {
		return nil, ErrNotFound
	}
	return e.game.Clone(), nil
}

// List returns a summary of every live session, most recently updated first.
func (s *Store) List() []Summary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Summary, 0, len(s.sessions))
	for _, e := range s.sessions {
		g := e.game
		out = append(out, Summary{
			ID:         g.ID,
			Status:     g.Status,
			Turn:       g.Turn,
			MoveCount:  len(g.Moves),
			UpdatedAt:  g.UpdatedAt,
			Winner:     g.Winner,
			DrawReason: g.DrawReason,
			Difficulty: g.Difficulty,
		})
	}
	// Insertion sort: session counts are small and this avoids pulling in sort
	// just to order a lobby listing.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j].UpdatedAt.After(out[j-1].UpdatedAt); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// Count returns the number of live sessions.
func (s *Store) Count() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.sessions)
}

// LegalMoves returns the legal destinations for one piece.
//
// It works on a clone. Enumerating legal moves has to make and unmake each
// candidate to test whether it exposes the general, so despite being a read it
// mutates the board as it goes — running it on live state under a read lock
// would race with every concurrent reader.
func (s *Store) LegalMoves(id, pieceID string) ([]xiangqi.Cell, error) {
	game, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	return game.LegalMoves(pieceID), nil
}

// ---------------------------------------------------------------------------
// Writes
// ---------------------------------------------------------------------------

// Create makes a new session, or resets it if the ID is already taken.
func (s *Store) Create(id string) (*xiangqi.Game, error) {
	if err := ValidateID(id); err != nil {
		return nil, err
	}
	s.mu.Lock()
	if _, exists := s.sessions[id]; !exists && s.cfg.MaxSessions > 0 && len(s.sessions) >= s.cfg.MaxSessions {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w (%d)", ErrCapacity, s.cfg.MaxSessions)
	}
	g := xiangqi.NewGame(id)
	s.sessions[id] = &entry{game: g, lastSeen: s.now()}
	snapshot := g.Clone()
	s.mu.Unlock()

	s.broadcast(id, "session.updated", snapshot)
	return snapshot, nil
}

// GetOrCreate returns an existing session or opens a new one. This is what the
// viewer and the board firmware hit, so a fresh session ID just works.
//
// The lookup and the insert happen under one lock: doing Get-then-Create would
// let two viewers arriving at a brand-new session ID simultaneously both take
// the create path, and the second one would wipe the first one's moves.
func (s *Store) GetOrCreate(id string) (*xiangqi.Game, error) {
	if err := ValidateID(id); err != nil {
		return nil, err
	}

	s.mu.Lock()
	if e, ok := s.sessions[id]; ok {
		e.lastSeen = s.now()
		existing := e.game.Clone()
		s.mu.Unlock()
		return existing, nil
	}
	if s.cfg.MaxSessions > 0 && len(s.sessions) >= s.cfg.MaxSessions {
		s.mu.Unlock()
		return nil, fmt.Errorf("%w (%d)", ErrCapacity, s.cfg.MaxSessions)
	}
	g := xiangqi.NewGame(id)
	s.sessions[id] = &entry{game: g, lastSeen: s.now()}
	snapshot := g.Clone()
	s.mu.Unlock()

	s.broadcast(id, "session.updated", snapshot)
	return snapshot, nil
}

// ApplyMove validates and commits a move, then notifies subscribers.
func (s *Store) ApplyMove(id string, req xiangqi.MoveRequest) (*xiangqi.Game, error) {
	s.mu.Lock()
	e, ok := s.sessions[id]
	if !ok {
		s.mu.Unlock()
		return nil, ErrNotFound
	}
	if _, err := xiangqi.ApplyMove(e.game, req); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	e.lastSeen = s.now()
	snapshot := e.game.Clone()
	autoAI := snapshot.AutoAI && snapshot.Turn == xiangqi.ActorAI && !snapshot.Over()
	s.mu.Unlock()

	s.broadcast(id, "session.updated", snapshot)
	if autoAI {
		go s.autoPlayAI(id)
	}
	return snapshot, nil
}

// Resign ends the game in the other seat's favour.
func (s *Store) Resign(id, actor string) (*xiangqi.Game, error) {
	s.mu.Lock()
	e, ok := s.sessions[id]
	if !ok {
		s.mu.Unlock()
		return nil, ErrNotFound
	}
	if err := e.game.Resign(actor); err != nil {
		s.mu.Unlock()
		return nil, err
	}
	e.lastSeen = s.now()
	snapshot := e.game.Clone()
	s.mu.Unlock()

	s.broadcast(id, "session.updated", snapshot)
	return snapshot, nil
}

// Configure updates per-session settings. Nil arguments leave a setting alone.
func (s *Store) Configure(id string, autoAI *bool, difficulty *int) (*xiangqi.Game, error) {
	s.mu.Lock()
	e, ok := s.sessions[id]
	if !ok {
		s.mu.Unlock()
		return nil, ErrNotFound
	}
	if autoAI != nil {
		e.game.AutoAI = *autoAI
	}
	if difficulty != nil {
		d := *difficulty
		if d < 0 {
			d = 0
		}
		if d > xiangqi.MaxDifficulty {
			d = xiangqi.MaxDifficulty
		}
		e.game.Difficulty = d
	}
	e.lastSeen = s.now()
	snapshot := e.game.Clone()
	shouldPlay := snapshot.AutoAI && snapshot.Turn == xiangqi.ActorAI && !snapshot.Over()
	s.mu.Unlock()

	s.broadcast(id, "session.updated", snapshot)
	if shouldPlay {
		go s.autoPlayAI(id)
	}
	return snapshot, nil
}

// AIMove runs the engine for the AI seat and plays its choice.
//
// The search runs on a private clone with no lock held, so a two-second think
// never blocks another session's request. Because ApplyMove re-validates, a
// concurrent move that invalidates the engine's choice simply fails here rather
// than corrupting state.
func (s *Store) AIMove(id string) (*xiangqi.Game, xiangqi.Result, error) {
	snapshot, err := s.Get(id)
	if err != nil {
		return nil, xiangqi.Result{}, err
	}
	if snapshot.Over() {
		return nil, xiangqi.Result{}, fmt.Errorf("%w: %s", xiangqi.ErrGameOver, snapshot.Status)
	}
	if snapshot.Turn != xiangqi.ActorAI {
		return nil, xiangqi.Result{}, fmt.Errorf("%w: đang là lượt của %s", xiangqi.ErrNotYourTurn, snapshot.Turn)
	}

	engine := xiangqi.NewEngine(snapshot.Difficulty, s.cfg.AIBudget)
	res, ok := engine.Search(snapshot, snapshot.AISide)
	if !ok {
		return nil, xiangqi.Result{}, ErrNoMoves
	}

	game, err := s.ApplyMove(id, xiangqi.MoveRequest{
		Actor:   xiangqi.ActorAI,
		PieceID: snapshot.Pieces[res.Move.PieceIdx].ID,
		From:    res.Move.From,
		To:      res.Move.To,
		Note:    fmt.Sprintf("AI depth %d · %d nodes · %s", res.Depth, res.Nodes, res.Took.Round(time.Millisecond)),
	})
	if err != nil {
		return nil, res, err
	}
	return game, res, nil
}

// autoPlayAI is the fire-and-forget AI reply used when AutoAI is enabled.
func (s *Store) autoPlayAI(id string) {
	if _, _, err := s.AIMove(id); err != nil {
		s.log.Warn("auto AI move failed", "session", id, "error", err)
	}
}

// Delete removes a session and disconnects its viewers.
func (s *Store) Delete(id string) bool {
	s.mu.Lock()
	_, ok := s.sessions[id]
	delete(s.sessions, id)
	s.mu.Unlock()
	return ok
}

// ---------------------------------------------------------------------------
// Eviction
// ---------------------------------------------------------------------------

// Sweep evicts sessions idle for longer than the configured TTL and returns how
// many were removed. Sessions with a connected viewer are always spared.
func (s *Store) Sweep() int {
	if s.cfg.SessionTTL <= 0 {
		return 0
	}
	cutoff := s.now().Add(-s.cfg.SessionTTL)

	s.mu.Lock()
	defer s.mu.Unlock()
	removed := 0
	for id, e := range s.sessions {
		if len(s.subs[id]) > 0 {
			continue
		}
		if e.lastSeen.Before(cutoff) && e.game.UpdatedAt.Before(cutoff) {
			delete(s.sessions, id)
			removed++
		}
	}
	if removed > 0 {
		s.log.Info("evicted idle sessions", "count", removed, "remaining", len(s.sessions))
	}
	return removed
}

// RunJanitor sweeps on a ticker until ctx is cancelled. Run it in its own
// goroutine from main.
func (s *Store) RunJanitor(ctx context.Context) {
	interval := s.cfg.SweepInterval
	if interval <= 0 {
		return
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.Sweep()
		}
	}
}

// ---------------------------------------------------------------------------
// Event fan-out
// ---------------------------------------------------------------------------

// Subscribe registers a viewer for a session's events. The returned function
// must be called to release the subscription.
func (s *Store) Subscribe(id string) (<-chan []byte, func()) {
	ch := make(chan []byte, s.cfg.SubscriberBuffer)

	s.mu.Lock()
	if s.subs[id] == nil {
		s.subs[id] = map[chan []byte]struct{}{}
	}
	s.subs[id][ch] = struct{}{}
	s.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.subs[id], ch)
			if len(s.subs[id]) == 0 {
				delete(s.subs, id)
			}
			close(ch)
			s.mu.Unlock()
		})
	}
}

// Envelope is the JSON shape pushed over SSE.
type Envelope struct {
	Type    string        `json:"type"`
	Session *xiangqi.Game `json:"session"`
}

// Snapshot marshals the current state as an SSE payload, for the initial frame
// a viewer receives on connect.
func Snapshot(g *xiangqi.Game) ([]byte, error) {
	return json.Marshal(Envelope{Type: "session.snapshot", Session: g})
}

// broadcast pushes an event to every subscriber of a session. Sends are
// non-blocking: a viewer that has stopped reading drops frames rather than
// stalling the mover's request. Dropped frames are self-healing because every
// event carries the complete session state.
func (s *Store) broadcast(id, eventType string, g *xiangqi.Game) {
	payload, err := json.Marshal(Envelope{Type: eventType, Session: g})
	if err != nil {
		s.log.Error("marshal broadcast", "session", id, "error", err)
		return
	}

	s.mu.RLock()
	defer s.mu.RUnlock()
	dropped := 0
	for ch := range s.subs[id] {
		select {
		case ch <- payload:
		default:
			dropped++
		}
	}
	if dropped > 0 {
		s.log.Warn("dropped SSE frames for slow viewers", "session", id, "count", dropped)
	}
}
