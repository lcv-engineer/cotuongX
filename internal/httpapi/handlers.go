package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"time"

	"cotuongx/internal/store"
	"cotuongx/internal/xiangqi"
)

// maxBodyBytes caps request bodies. A move is a few hundred bytes; anything
// larger is either a bug or an attempt to make the server allocate.
const maxBodyBytes = 64 << 10

// heartbeatInterval keeps SSE connections alive through proxies that cull idle
// streams.
const heartbeatInterval = 20 * time.Second

// Server holds the dependencies every handler needs.
type Server struct {
	Store         *store.Store
	StaticDir     string
	HardwareToken string
	Version       string
	// StartedAt drives the uptime figure in /healthz.
	StartedAt time.Time
}

// ---------------------------------------------------------------------------
// Response helpers
// ---------------------------------------------------------------------------

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// statusFor maps a domain or store error to the HTTP status that describes it.
// Returning 400 for everything makes client-side handling guesswork.
func statusFor(err error) int {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, store.ErrInvalidID):
		return http.StatusBadRequest
	case errors.Is(err, store.ErrCapacity):
		return http.StatusServiceUnavailable
	case errors.Is(err, xiangqi.ErrGameOver),
		errors.Is(err, xiangqi.ErrNotYourTurn),
		errors.Is(err, xiangqi.ErrNotYourPiece),
		errors.Is(err, store.ErrNoMoves):
		return http.StatusConflict
	case errors.Is(err, xiangqi.ErrNoPiece):
		return http.StatusNotFound
	case errors.Is(err, xiangqi.ErrIllegalMove):
		return http.StatusUnprocessableEntity
	default:
		return http.StatusBadRequest
	}
}

func writeDomainError(w http.ResponseWriter, err error) {
	writeError(w, statusFor(err), err.Error())
}

// decodeJSON reads a size-limited, strictly-typed JSON body.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid json body: %w", err)
	}
	return nil
}

// sessionID pulls the {id} path value and validates it before it can reach the
// store, the logs or the UI.
func sessionID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if err := store.ValidateID(id); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return "", false
	}
	return id, true
}

// ---------------------------------------------------------------------------
// Pages
// ---------------------------------------------------------------------------

func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/view?session_id=demo", http.StatusFound)
}

func (s *Server) servePage(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, filepath.Join(s.StaticDir, name))
	}
}

// ---------------------------------------------------------------------------
// Operational endpoints
// ---------------------------------------------------------------------------

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"version":  s.Version,
		"uptime_s": int(time.Since(s.StartedAt).Seconds()),
		"sessions": s.Store.Count(),
	})
}

// handleReadyz reports whether the process should receive traffic. It is
// separate from /healthz so an orchestrator can drain a pod without restarting
// it.
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}

// ---------------------------------------------------------------------------
// Session collection
// ---------------------------------------------------------------------------

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Store.List())
}

func (s *Server) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("session_id")
	if id == "" {
		id = fmt.Sprintf("session-%d", time.Now().UnixNano()/1e6)
	}
	game, err := s.Store.Create(id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, game)
}

// ---------------------------------------------------------------------------
// Single session
// ---------------------------------------------------------------------------

// handleGetSession returns the session, opening it if this is the first request
// for that ID. Create-on-read is what lets a viewer link be shared before the
// match has started.
func (s *Server) handleGetSession(w http.ResponseWriter, r *http.Request) {
	id, ok := sessionID(w, r)
	if !ok {
		return
	}
	game, err := s.Store.GetOrCreate(id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, game)
}

func (s *Server) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	id, ok := sessionID(w, r)
	if !ok {
		return
	}
	if !s.Store.Delete(id) {
		writeError(w, http.StatusNotFound, store.ErrNotFound.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	id, ok := sessionID(w, r)
	if !ok {
		return
	}
	game, err := s.Store.Create(id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, game)
}

func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	id, ok := sessionID(w, r)
	if !ok {
		return
	}
	var req xiangqi.MoveRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.Store.GetOrCreate(id); err != nil {
		writeDomainError(w, err)
		return
	}
	game, err := s.Store.ApplyMove(id, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, game)
}

// handleHardware ingests a sensor-confirmed move from the physical board.
//
// The body is the same as /moves, but the actor is always inferred from whose
// turn it is: the board reports what physically happened and does not need to
// know which seat is which. The response carries next_actor so the firmware can
// light the correct side's indicator.
func (s *Server) handleHardware(w http.ResponseWriter, r *http.Request) {
	if s.HardwareToken != "" && r.Header.Get("X-Board-Token") != s.HardwareToken {
		writeError(w, http.StatusUnauthorized, "invalid or missing X-Board-Token")
		return
	}
	id, ok := sessionID(w, r)
	if !ok {
		return
	}
	var req xiangqi.MoveRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	req.Actor = "" // always infer from turn
	if req.Note == "" {
		req.Note = "sensor-confirmed move"
	}
	if _, err := s.Store.GetOrCreate(id); err != nil {
		writeDomainError(w, err)
		return
	}
	game, err := s.Store.ApplyMove(id, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, hardwareResponse{
		Session:   game,
		NextActor: game.Turn,
		Path:      game.LastMove.Path,
	})
}

// hardwareResponse is what the board firmware acts on: which side's indicator to
// light, and the waypoints to drive the gantry through.
type hardwareResponse struct {
	Session   *xiangqi.Game  `json:"session"`
	NextActor string         `json:"next_actor"`
	Path      []xiangqi.Cell `json:"path"`
}

func (s *Server) handleAIMove(w http.ResponseWriter, r *http.Request) {
	id, ok := sessionID(w, r)
	if !ok {
		return
	}
	if _, err := s.Store.GetOrCreate(id); err != nil {
		writeDomainError(w, err)
		return
	}
	game, res, err := s.Store.AIMove(id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, aiMoveResponse{
		Session: game,
		Search: searchInfo{
			Depth:   res.Depth,
			Score:   res.Score,
			Nodes:   res.Nodes,
			TookMS:  res.Took.Milliseconds(),
			From:    res.Move.From,
			To:      res.Move.To,
			Capture: res.Move.Capture,
			PieceID: game.LastMove.PieceID,
		},
	})
}

// aiMoveResponse carries the new state plus what the engine did to reach it.
type aiMoveResponse struct {
	Session *xiangqi.Game `json:"session"`
	Search  searchInfo    `json:"search"`
}

// searchInfo is engine telemetry. It is exposed so the UI can show how hard the
// machine thought, and so a strength regression is visible without a profiler.
type searchInfo struct {
	Depth   int          `json:"depth"`
	Score   int          `json:"score"`
	Nodes   int          `json:"nodes"`
	TookMS  int64        `json:"took_ms"`
	From    xiangqi.Cell `json:"from"`
	To      xiangqi.Cell `json:"to"`
	Capture bool         `json:"capture"`
	PieceID string       `json:"piece_id"`
}

func (s *Server) handleResign(w http.ResponseWriter, r *http.Request) {
	id, ok := sessionID(w, r)
	if !ok {
		return
	}
	var body struct {
		Actor string `json:"actor"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Actor == "" {
		body.Actor = xiangqi.ActorPlayer
	}
	game, err := s.Store.Resign(id, body.Actor)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, game)
}

// handleConfig updates per-session settings. Absent fields are left unchanged,
// which is why the struct uses pointers.
func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	id, ok := sessionID(w, r)
	if !ok {
		return
	}
	var body struct {
		AutoAI     *bool `json:"auto_ai"`
		Difficulty *int  `json:"difficulty"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.Store.GetOrCreate(id); err != nil {
		writeDomainError(w, err)
		return
	}
	game, err := s.Store.Configure(id, body.AutoAI, body.Difficulty)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, game)
}

func (s *Server) handleLegalMoves(w http.ResponseWriter, r *http.Request) {
	id, ok := sessionID(w, r)
	if !ok {
		return
	}
	pieceID := r.URL.Query().Get("piece_id")
	if pieceID == "" {
		writeError(w, http.StatusBadRequest, "piece_id query param required")
		return
	}
	moves, err := s.Store.LegalMoves(id, pieceID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"piece_id":    pieceID,
		"legal_moves": moves,
	})
}

// ---------------------------------------------------------------------------
// Server-Sent Events
// ---------------------------------------------------------------------------

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := sessionID(w, r)
	if !ok {
		return
	}
	flusher, canFlush := w.(http.Flusher)
	if !canFlush {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	game, err := s.Store.GetOrCreate(id)
	if err != nil {
		writeDomainError(w, err)
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	// Disable proxy buffering (nginx); without it the stream arrives in chunks.
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// Subscribe before sending the snapshot so no update can slip through the
	// gap between the two.
	ch, unsubscribe := s.Store.Subscribe(id)
	defer unsubscribe()

	if payload, err := store.Snapshot(game); err == nil {
		// Safe despite looking like an injection point: payload is the output of
		// json.Marshal, which escapes newlines, so no field can inject the blank
		// line that would terminate an SSE frame. The response is served as
		// text/event-stream with nosniff, so it is never parsed as HTML.
		fmt.Fprintf(w, "data: %s\n\n", payload) // #nosec G705
		flusher.Flush()
	}

	heartbeat := time.NewTicker(heartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case msg, open := <-ch:
			if !open {
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		case <-heartbeat.C:
			fmt.Fprint(w, ": heartbeat\n\n")
			flusher.Flush()
		}
	}
}
