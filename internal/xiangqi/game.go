package xiangqi

import (
	"errors"
	"fmt"
	"time"
)

// Sentinel errors so the HTTP layer can pick an accurate status code instead of
// blanket-400ing every rejection.
var (
	// ErrGameOver means the match has already finished.
	ErrGameOver = errors.New("ván cờ đã kết thúc")
	// ErrNotYourTurn means the actor tried to move out of turn.
	ErrNotYourTurn = errors.New("chưa đến lượt của bạn")
	// ErrNotYourPiece means the actor tried to move the opponent's piece.
	ErrNotYourPiece = errors.New("không thể di chuyển quân của đối phương")
	// ErrNoPiece means no live piece matched the request.
	ErrNoPiece = errors.New("không tìm thấy quân cờ")
	// ErrIllegalMove means the move violates the rules of Xiangqi.
	ErrIllegalMove = errors.New("nước đi không hợp lệ")
)

// MoveDuration is how long the gantry is assumed to take to execute a move; it
// drives the viewer's animation timing.
const MoveDuration = 1200 * time.Millisecond

// ApplyMove validates req against the full rule set and, if legal, commits it
// to g. On any error g is left untouched.
//
// When req.PieceID is set it selects the piece and req.From is ignored;
// otherwise the piece is looked up by req.From. An empty req.Actor defaults to
// whoever is on turn, which is what lets the physical board post moves without
// tracking seats.
func ApplyMove(g *Game, req MoveRequest) (Move, error) {
	if g.Over() {
		return Move{}, fmt.Errorf("%w (%s)", ErrGameOver, g.Status)
	}

	actor := req.Actor
	if actor == "" {
		actor = g.Turn
	}
	if actor != ActorPlayer && actor != ActorAI {
		return Move{}, fmt.Errorf("%w: actor không hợp lệ %q", ErrIllegalMove, actor)
	}
	if actor != g.Turn {
		return Move{}, fmt.Errorf("%w: đang là lượt của %s", ErrNotYourTurn, g.Turn)
	}

	var idx int
	if req.PieceID != "" {
		idx = g.FindPiece(req.PieceID)
		if idx < 0 {
			return Move{}, fmt.Errorf("%w: %s", ErrNoPiece, req.PieceID)
		}
	} else {
		if !req.From.InBounds() {
			return Move{}, fmt.Errorf("%w: ô %s nằm ngoài bàn cờ", ErrIllegalMove, req.From.Name())
		}
		idx = g.PieceIndexAt(req.From.X, req.From.Y)
		if idx < 0 {
			return Move{}, fmt.Errorf("%w tại %s", ErrNoPiece, req.From.Name())
		}
	}

	piece := &g.Pieces[idx]
	if piece.Side != g.SideForActor(actor) {
		return Move{}, fmt.Errorf("%w (%s là quân %s)", ErrNotYourPiece, piece.ID, piece.Side)
	}

	if !req.To.InBounds() {
		return Move{}, fmt.Errorf("%w: ô %s nằm ngoài bàn cờ", ErrIllegalMove, req.To.Name())
	}
	from := piece.Cell()
	if from == req.To {
		return Move{}, fmt.Errorf("%w: quân đang ở tại %s rồi", ErrIllegalMove, req.To.Name())
	}
	if v := g.PieceIndexAt(req.To.X, req.To.Y); v >= 0 && g.Pieces[v].Side == piece.Side {
		return Move{}, fmt.Errorf("%w: không thể ăn quân mình tại %s", ErrIllegalMove, req.To.Name())
	}
	if err := g.checkMove(piece, req.To); err != nil {
		// Both are wrapped: callers match on ErrIllegalMove, while the specific
		// rule violation stays inspectable underneath it.
		return Move{}, fmt.Errorf("%w: %w", ErrIllegalMove, err)
	}

	// The move must not leave (or place) the mover's own general in check.
	u := g.MakeMove(idx, req.To)
	if g.InCheck(piece.Side) {
		g.UnmakeMove(u)
		return Move{}, fmt.Errorf("%w: nước đi này khiến tướng của bạn bị chiếu", ErrIllegalMove)
	}

	// ---- committed from here on ----
	captured := ""
	if u.capturedIdx >= 0 {
		captured = g.Pieces[u.capturedIdx].ID
		g.plySinceCapture = 0
	} else {
		g.plySinceCapture++
	}

	now := time.Now().UTC()
	move := Move{
		ID:        len(g.Moves) + 1,
		Actor:     actor,
		Side:      piece.Side,
		PieceID:   piece.ID,
		From:      from,
		To:        req.To,
		Captured:  captured,
		Path:      PlanPath(g, idx, from, req.To),
		StartedAt: now,
		EndedAt:   now.Add(MoveDuration),
		Note:      req.Note,
	}
	g.Moves = append(g.Moves, move)
	last := move // own copy: appending to Moves may reallocate the backing array
	g.LastMove = &last
	g.Turn = NextActor(actor)
	g.UpdatedAt = now

	g.updateStatus(actor)
	return move, nil
}

// updateStatus recomputes Status/Winner after `mover` has just played.
func (g *Game) updateStatus(mover string) {
	defender := Opponent(g.SideForActor(mover))

	if !g.HasLegalMove(defender) {
		// Xiangqi differs from Western chess here: a player with no legal move
		// loses, whether or not they are in check. Checkmate and stalemate are
		// reported separately so the UI can word the result correctly, but both
		// award the win to the mover.
		if g.InCheck(defender) {
			g.Status = StatusCheckmate
		} else {
			g.Status = StatusStalemate
		}
		g.Winner = mover
		return
	}

	if g.plySinceCapture >= MoveLimitPlies {
		g.Status = StatusDraw
		g.DrawReason = DrawMoveLimit
		g.Winner = ""
		return
	}

	h := g.Hash()
	g.repetitions[h]++
	if g.repetitions[h] >= 3 {
		g.Status = StatusDraw
		g.DrawReason = DrawRepetition
		g.Winner = ""
		return
	}

	if g.InCheck(defender) {
		g.Status = StatusCheck
	} else {
		g.Status = StatusPlaying
	}
}

// Resign ends the game in favour of the other seat.
func (g *Game) Resign(actor string) error {
	if g.Over() {
		return fmt.Errorf("%w (%s)", ErrGameOver, g.Status)
	}
	if actor != ActorPlayer && actor != ActorAI {
		return fmt.Errorf("%w: actor không hợp lệ %q", ErrIllegalMove, actor)
	}
	g.Status = StatusCheckmate
	g.Winner = NextActor(actor)
	g.UpdatedAt = time.Now().UTC()
	return nil
}
