package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	boardWidth  = 9
	boardHeight = 10
)

type Piece struct {
	ID    string `json:"id"`
	Side  string `json:"side"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Alive bool   `json:"alive"`
}

type Move struct {
	ID        int       `json:"id"`
	Actor     string    `json:"actor"`
	PieceID   string    `json:"piece_id"`
	From      Cell      `json:"from"`
	To        Cell      `json:"to"`
	Captured  string    `json:"captured,omitempty"`
	Path      []Cell    `json:"path"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
	Note      string    `json:"note"`
}

type Cell struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type Session struct {
	ID         string    `json:"id"`
	Status     string    `json:"status"`
	Turn       string    `json:"turn"`
	PlayerSide string    `json:"player_side"`
	AISide     string    `json:"ai_side"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	Pieces     []Piece   `json:"pieces"`
	Moves      []Move    `json:"moves"`
	LastMove   *Move     `json:"last_move,omitempty"`
}

type Store struct {
	mu       sync.RWMutex
	sessions map[string]*Session
	clients  map[string]map[chan []byte]struct{}
}

func NewStore() *Store {
	return &Store{
		sessions: map[string]*Session{},
		clients:  map[string]map[chan []byte]struct{}{},
	}
}

func (s *Store) Get(id string) (*Session, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	session, ok := s.sessions[id]
	if !ok {
		return nil, false
	}
	return cloneSession(session), true
}

func (s *Store) UpsertDemo(id string) *Session {
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.sessions[id]; ok {
		return cloneSession(existing)
	}
	session := newInitialSession(id)
	s.sessions[id] = session
	return cloneSession(session)
}

func (s *Store) Reset(id string) *Session {
	s.mu.Lock()
	session := newInitialSession(id)
	s.sessions[id] = session
	s.mu.Unlock()
	s.broadcastSession(id)
	return cloneSession(session)
}

func (s *Store) ApplyMove(sessionID string, req MoveRequest) (*Session, error) {
	s.mu.Lock()
	session, ok := s.sessions[sessionID]
	if !ok {
		session = newInitialSession(sessionID)
		s.sessions[sessionID] = session
	}
	move, err := applyMoveLocked(session, req)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	session.LastMove = &move
	session.Moves = append(session.Moves, move)
	session.Turn = nextTurn(req.Actor)
	session.Status = "synced"
	session.UpdatedAt = time.Now()
	s.mu.Unlock()

	s.broadcastSession(sessionID)
	current, _ := s.Get(sessionID)
	return current, nil
}

func (s *Store) Subscribe(sessionID string) (chan []byte, func()) {
	ch := make(chan []byte, 8)
	s.mu.Lock()
	if s.clients[sessionID] == nil {
		s.clients[sessionID] = map[chan []byte]struct{}{}
	}
	s.clients[sessionID][ch] = struct{}{}
	s.mu.Unlock()

	return ch, func() {
		s.mu.Lock()
		delete(s.clients[sessionID], ch)
		close(ch)
		s.mu.Unlock()
	}
}

func (s *Store) broadcastSession(sessionID string) {
	session, ok := s.Get(sessionID)
	if !ok {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"type":    "session.updated",
		"session": session,
	})
	if err != nil {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for ch := range s.clients[sessionID] {
		select {
		case ch <- payload:
		default:
		}
	}
}

type MoveRequest struct {
	Actor   string `json:"actor"`
	From    Cell   `json:"from"`
	To      Cell   `json:"to"`
	Note    string `json:"note"`
	PieceID string `json:"piece_id"`
}

func main() {
	store := NewStore()
	store.UpsertDemo("demo")

	mux := http.NewServeMux()
	app := &App{store: store}
	mux.HandleFunc("/", app.handleHome)
	mux.HandleFunc("/view", app.handleView)
	mux.HandleFunc("/api/sessions", app.handleSessions)
	mux.HandleFunc("/api/sessions/", app.handleSessionByID)
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("web/static"))))

	server := &http.Server{
		Addr:              ":8080",
		Handler:           requestLogger(mux),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Printf("cotuongX viewer running at http://localhost%s/view?session_id=demo", server.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown error: %v", err)
	}
}

type App struct {
	store *Store
}

func (a *App) handleHome(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/view?session_id=demo", http.StatusFound)
}

func (a *App) handleView(w http.ResponseWriter, r *http.Request) {
	http.ServeFile(w, r, filepath.Join("web", "static", "index.html"))
}

func (a *App) handleSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("session_id"))
	if id == "" {
		id = fmt.Sprintf("session-%d", time.Now().Unix())
	}
	writeJSON(w, http.StatusCreated, a.store.Reset(id))
}

func (a *App) handleSessionByID(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/sessions/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		writeError(w, http.StatusNotFound, "missing session id")
		return
	}
	sessionID := parts[0]
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}

	switch {
	case r.Method == http.MethodGet && action == "":
		a.store.UpsertDemo(sessionID)
		session, _ := a.store.Get(sessionID)
		writeJSON(w, http.StatusOK, session)
	case r.Method == http.MethodPost && action == "reset":
		writeJSON(w, http.StatusOK, a.store.Reset(sessionID))
	case r.Method == http.MethodPost && action == "moves":
		var req MoveRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json body")
			return
		}
		session, err := a.store.ApplyMove(sessionID, req)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, session)
	case r.Method == http.MethodPost && action == "demo-step":
		session, err := a.demoStep(sessionID)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, session)
	case r.Method == http.MethodGet && action == "events":
		a.handleEvents(w, r, sessionID)
	default:
		writeError(w, http.StatusNotFound, "route not found")
	}
}

func (a *App) handleEvents(w http.ResponseWriter, r *http.Request, sessionID string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	a.store.UpsertDemo(sessionID)
	if session, ok := a.store.Get(sessionID); ok {
		payload, _ := json.Marshal(map[string]any{"type": "session.snapshot", "session": session})
		fmt.Fprintf(w, "data: %s\n\n", payload)
		flusher.Flush()
	}

	ch, unsubscribe := a.store.Subscribe(sessionID)
	defer unsubscribe()

	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		case <-heartbeat.C:
			fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		}
	}
}

func (a *App) demoStep(sessionID string) (*Session, error) {
	session, _ := a.store.Get(sessionID)
	if session == nil {
		a.store.UpsertDemo(sessionID)
		session, _ = a.store.Get(sessionID)
	}
	script := []MoveRequest{
		{Actor: "player", From: Cell{X: 4, Y: 6}, To: Cell{X: 4, Y: 5}, Note: "Player advances center soldier"},
		{Actor: "ai", From: Cell{X: 4, Y: 3}, To: Cell{X: 4, Y: 4}, Note: "AI mirrors with center soldier"},
		{Actor: "player", From: Cell{X: 1, Y: 9}, To: Cell{X: 2, Y: 7}, Note: "Player develops horse"},
		{Actor: "ai", From: Cell{X: 7, Y: 0}, To: Cell{X: 6, Y: 2}, Note: "AI develops horse"},
		{Actor: "player", From: Cell{X: 1, Y: 7}, To: Cell{X: 4, Y: 7}, Note: "Player cannon shifts to center"},
		{Actor: "ai", From: Cell{X: 1, Y: 2}, To: Cell{X: 4, Y: 2}, Note: "AI cannon contests central file"},
	}
	req := script[len(session.Moves)%len(script)]
	return a.store.ApplyMove(sessionID, req)
}

func applyMoveLocked(session *Session, req MoveRequest) (Move, error) {
	if req.Actor == "" {
		req.Actor = session.Turn
	}
	pieceIndex := -1
	for i := range session.Pieces {
		p := session.Pieces[i]
		if !p.Alive {
			continue
		}
		if req.PieceID != "" && p.ID == req.PieceID {
			pieceIndex = i
			break
		}
		if req.PieceID == "" && p.X == req.From.X && p.Y == req.From.Y {
			pieceIndex = i
			break
		}
	}
	if pieceIndex == -1 {
		return Move{}, fmt.Errorf("no live piece at %s", cellName(req.From))
	}
	piece := &session.Pieces[pieceIndex]
	if !inBounds(req.To) {
		return Move{}, fmt.Errorf("target %s is outside board", cellName(req.To))
	}

	captured := ""
	for i := range session.Pieces {
		if i == pieceIndex || !session.Pieces[i].Alive {
			continue
		}
		if session.Pieces[i].X == req.To.X && session.Pieces[i].Y == req.To.Y {
			if session.Pieces[i].Side == piece.Side {
				return Move{}, fmt.Errorf("target %s is occupied by same side", cellName(req.To))
			}
			session.Pieces[i].Alive = false
			captured = session.Pieces[i].ID
		}
	}

	from := Cell{X: piece.X, Y: piece.Y}
	piece.X = req.To.X
	piece.Y = req.To.Y

	now := time.Now()
	return Move{
		ID:        len(session.Moves) + 1,
		Actor:     req.Actor,
		PieceID:   piece.ID,
		From:      from,
		To:        req.To,
		Captured:  captured,
		Path:      planPath(from, req.To),
		StartedAt: now,
		EndedAt:   now.Add(1200 * time.Millisecond),
		Note:      req.Note,
	}, nil
}

func newInitialSession(id string) *Session {
	now := time.Now()
	return &Session{
		ID:         id,
		Status:     "waiting_for_human",
		Turn:       "player",
		PlayerSide: "red",
		AISide:     "black",
		CreatedAt:  now,
		UpdatedAt:  now,
		Pieces:     initialPieces(),
		Moves:      []Move{},
	}
}

func initialPieces() []Piece {
	pieces := []Piece{}
	add := func(id, side, kind, label string, x, y int) {
		pieces = append(pieces, Piece{ID: id, Side: side, Kind: kind, Label: label, X: x, Y: y, Alive: true})
	}

	for _, side := range []struct {
		name    string
		homeY   int
		cannonY int
		pawnY   int
		labels  map[string]string
	}{
		{"black", 0, 2, 3, map[string]string{"general": "將", "advisor": "士", "elephant": "象", "horse": "馬", "chariot": "車", "cannon": "炮", "soldier": "卒"}},
		{"red", 9, 7, 6, map[string]string{"general": "帥", "advisor": "仕", "elephant": "相", "horse": "傌", "chariot": "俥", "cannon": "砲", "soldier": "兵"}},
	} {
		prefix := string(side.name[0])
		add(prefix+"-r1", side.name, "chariot", side.labels["chariot"], 0, side.homeY)
		add(prefix+"-h1", side.name, "horse", side.labels["horse"], 1, side.homeY)
		add(prefix+"-e1", side.name, "elephant", side.labels["elephant"], 2, side.homeY)
		add(prefix+"-a1", side.name, "advisor", side.labels["advisor"], 3, side.homeY)
		add(prefix+"-g", side.name, "general", side.labels["general"], 4, side.homeY)
		add(prefix+"-a2", side.name, "advisor", side.labels["advisor"], 5, side.homeY)
		add(prefix+"-e2", side.name, "elephant", side.labels["elephant"], 6, side.homeY)
		add(prefix+"-h2", side.name, "horse", side.labels["horse"], 7, side.homeY)
		add(prefix+"-r2", side.name, "chariot", side.labels["chariot"], 8, side.homeY)
		add(prefix+"-c1", side.name, "cannon", side.labels["cannon"], 1, side.cannonY)
		add(prefix+"-c2", side.name, "cannon", side.labels["cannon"], 7, side.cannonY)
		for i, x := range []int{0, 2, 4, 6, 8} {
			add(fmt.Sprintf("%s-s%d", prefix, i+1), side.name, "soldier", side.labels["soldier"], x, side.pawnY)
		}
	}
	return pieces
}

func cloneSession(session *Session) *Session {
	c := *session
	c.Pieces = append([]Piece(nil), session.Pieces...)
	c.Moves = append([]Move(nil), session.Moves...)
	if c.Moves == nil {
		c.Moves = []Move{}
	}
	if session.LastMove != nil {
		last := *session.LastMove
		last.Path = append([]Cell(nil), session.LastMove.Path...)
		c.LastMove = &last
	}
	return &c
}

func planPath(from, to Cell) []Cell {
	path := []Cell{from}
	stepX := 0
	if to.X > from.X {
		stepX = 1
	} else if to.X < from.X {
		stepX = -1
	}
	for x := from.X + stepX; stepX != 0 && x != to.X+stepX; x += stepX {
		path = append(path, Cell{X: x, Y: from.Y})
	}
	stepY := 0
	if to.Y > from.Y {
		stepY = 1
	} else if to.Y < from.Y {
		stepY = -1
	}
	for y := from.Y + stepY; stepY != 0 && y != to.Y+stepY; y += stepY {
		if len(path) > 0 && path[len(path)-1].X == to.X && path[len(path)-1].Y == y {
			continue
		}
		path = append(path, Cell{X: to.X, Y: y})
	}
	if len(path) == 0 || path[len(path)-1] != to {
		path = append(path, to)
	}
	return path
}

func nextTurn(actor string) string {
	if actor == "ai" {
		return "player"
	}
	return "ai"
}

func cellName(c Cell) string {
	return fmt.Sprintf("%c%d", 'A'+c.X, c.Y+1)
}

func inBounds(c Cell) bool {
	return c.X >= 0 && c.X < boardWidth && c.Y >= 0 && c.Y < boardHeight
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start).Round(time.Millisecond))
	})
}
