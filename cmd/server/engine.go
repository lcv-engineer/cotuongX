package main

import "fmt"

// ---------------------------------------------------------------------------
// Low-level helpers
// ---------------------------------------------------------------------------

// pieceAt returns the live piece at (x, y), or nil if the cell is empty.
func pieceAt(session *Session, x, y int) *Piece {
	for i := range session.Pieces {
		p := &session.Pieces[i]
		if p.Alive && p.X == x && p.Y == y {
			return p
		}
	}
	return nil
}

// abs returns the absolute value of n.
func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// opponent returns the other side's name.
func opponent(side string) string {
	if side == "red" {
		return "black"
	}
	return "red"
}

// inPalace reports whether (x, y) is inside the 3×3 palace for side.
//
//	Red palace:   x ∈ [3,5], y ∈ [7,9]
//	Black palace: x ∈ [3,5], y ∈ [0,2]
func inPalace(side string, x, y int) bool {
	if x < 3 || x > 5 {
		return false
	}
	if side == "red" {
		return y >= 7 && y <= 9
	}
	return y >= 0 && y <= 2
}

// countBetween counts pieces strictly between two cells on the same rank or
// file.  Returns 0 if from and to are not on the same rank/file.
func countBetween(session *Session, from, to Cell) int {
	n := 0
	if from.X == to.X {
		lo, hi := from.Y+1, to.Y-1
		if from.Y > to.Y {
			lo, hi = to.Y+1, from.Y-1
		}
		for y := lo; y <= hi; y++ {
			if pieceAt(session, from.X, y) != nil {
				n++
			}
		}
	} else if from.Y == to.Y {
		lo, hi := from.X+1, to.X-1
		if from.X > to.X {
			lo, hi = to.X+1, from.X-1
		}
		for x := lo; x <= hi; x++ {
			if pieceAt(session, x, from.Y) != nil {
				n++
			}
		}
	}
	return n
}

// ---------------------------------------------------------------------------
// Per-piece move validators
// Each function assumes the caller already verified:
//   - piece is alive
//   - to is in bounds
//   - to is not occupied by a friendly piece
//
// ---------------------------------------------------------------------------

func validateChariot(s *Session, p *Piece, to Cell) error {
	if p.X != to.X && p.Y != to.Y {
		return fmt.Errorf("xe phải đi thẳng hàng hoặc thẳng cột")
	}
	if countBetween(s, Cell{X: p.X, Y: p.Y}, to) > 0 {
		return fmt.Errorf("đường đi của xe bị chắn")
	}
	return nil
}

func validateHorse(s *Session, p *Piece, to Cell) error {
	dx, dy := to.X-p.X, to.Y-p.Y
	if !((abs(dx) == 1 && abs(dy) == 2) || (abs(dx) == 2 && abs(dy) == 1)) {
		return fmt.Errorf("mã phải đi theo hình chữ L (1+2 hoặc 2+1 ô)")
	}
	// Leg-blocking ("chân mã"): the first step in the longer direction must be free.
	lx, ly := p.X, p.Y
	if abs(dx) == 2 {
		if dx > 0 {
			lx++
		} else {
			lx--
		}
	} else {
		if dy > 0 {
			ly++
		} else {
			ly--
		}
	}
	if pieceAt(s, lx, ly) != nil {
		return fmt.Errorf("chân mã bị chặn tại %s", cellName(Cell{X: lx, Y: ly}))
	}
	return nil
}

func validateElephant(s *Session, p *Piece, to Cell) error {
	dx, dy := to.X-p.X, to.Y-p.Y
	if abs(dx) != 2 || abs(dy) != 2 {
		return fmt.Errorf("tượng phải đi chéo đúng 2 ô")
	}
	// Cannot cross the river.
	if p.Side == "red" && to.Y < 5 {
		return fmt.Errorf("tượng đỏ không được qua sông")
	}
	if p.Side == "black" && to.Y > 4 {
		return fmt.Errorf("tượng đen không được qua sông")
	}
	// The midpoint ("mắt tượng") must be unblocked.
	mx, my := p.X+dx/2, p.Y+dy/2
	if pieceAt(s, mx, my) != nil {
		return fmt.Errorf("mắt tượng bị chặn tại %s", cellName(Cell{X: mx, Y: my}))
	}
	return nil
}

func validateAdvisor(s *Session, p *Piece, to Cell) error {
	dx, dy := to.X-p.X, to.Y-p.Y
	if abs(dx) != 1 || abs(dy) != 1 {
		return fmt.Errorf("sĩ phải đi chéo 1 ô")
	}
	if !inPalace(p.Side, to.X, to.Y) {
		return fmt.Errorf("sĩ phải ở trong cung")
	}
	return nil
}

func validateGeneral(s *Session, p *Piece, to Cell) error {
	dx, dy := to.X-p.X, to.Y-p.Y
	if !((abs(dx) == 1 && dy == 0) || (dx == 0 && abs(dy) == 1)) {
		return fmt.Errorf("tướng phải đi thẳng 1 ô")
	}
	if !inPalace(p.Side, to.X, to.Y) {
		return fmt.Errorf("tướng phải ở trong cung")
	}
	// The flying-general check is enforced after simulation in ValidateMove.
	return nil
}

func validateCannon(s *Session, p *Piece, to Cell) error {
	if p.X != to.X && p.Y != to.Y {
		return fmt.Errorf("pháo phải đi thẳng hàng hoặc thẳng cột")
	}
	between := countBetween(s, Cell{X: p.X, Y: p.Y}, to)
	isCapture := pieceAt(s, to.X, to.Y) != nil
	if isCapture {
		if between != 1 {
			return fmt.Errorf("pháo phải nhảy qua đúng 1 quân khi ăn")
		}
	} else {
		if between != 0 {
			return fmt.Errorf("pháo không được nhảy qua quân khi không ăn")
		}
	}
	return nil
}

func validateSoldier(s *Session, p *Piece, to Cell) error {
	dx, dy := to.X-p.X, to.Y-p.Y
	// Red advances by decreasing y (toward y=0); black by increasing y.
	fwd := 1        // black forward direction
	crossed := false // has the soldier crossed the river?
	if p.Side == "red" {
		fwd = -1
		crossed = p.Y <= 4 // red soldier on black's side
	} else {
		crossed = p.Y >= 5 // black soldier on red's side
	}

	if !crossed {
		if dx != 0 || dy != fwd {
			return fmt.Errorf("tốt chưa qua sông chỉ được tiến thẳng 1 ô")
		}
		return nil
	}
	// After crossing: forward or sideways, never backward.
	if (dx == 0 && dy == fwd) || (dy == 0 && abs(dx) == 1) {
		return nil
	}
	return fmt.Errorf("tốt đã qua sông có thể tiến hoặc đi ngang, không được lùi")
}

// ---------------------------------------------------------------------------
// Check detection
// ---------------------------------------------------------------------------

// simulateMove returns a cloned session with piece moved to `to` (capturing
// any enemy piece already there).  Used to test whether a move leaves the
// mover's general in check.
func simulateMove(session *Session, piece *Piece, to Cell) *Session {
	sim := cloneSession(session)
	// Capture any enemy at destination.
	for i := range sim.Pieces {
		q := &sim.Pieces[i]
		if q.Alive && q.ID != piece.ID && q.X == to.X && q.Y == to.Y {
			q.Alive = false
		}
	}
	// Move the piece.
	for i := range sim.Pieces {
		if sim.Pieces[i].ID == piece.ID {
			sim.Pieces[i].X = to.X
			sim.Pieces[i].Y = to.Y
			break
		}
	}
	return sim
}

// canAttack reports whether piece p can legally reach cell `to` under normal
// capture rules (used to detect check threats).  It does NOT recurse into
// flying-general; that is handled separately in isInCheck.
func canAttack(session *Session, p *Piece, to Cell) bool {
	from := Cell{X: p.X, Y: p.Y}
	switch p.Kind {
	case "chariot":
		return (from.X == to.X || from.Y == to.Y) &&
			countBetween(session, from, to) == 0

	case "horse":
		dx, dy := to.X-p.X, to.Y-p.Y
		if !((abs(dx) == 1 && abs(dy) == 2) || (abs(dx) == 2 && abs(dy) == 1)) {
			return false
		}
		lx, ly := p.X, p.Y
		if abs(dx) == 2 {
			if dx > 0 {
				lx++
			} else {
				lx--
			}
		} else {
			if dy > 0 {
				ly++
			} else {
				ly--
			}
		}
		return pieceAt(session, lx, ly) == nil

	case "elephant":
		dx, dy := to.X-p.X, to.Y-p.Y
		if abs(dx) != 2 || abs(dy) != 2 {
			return false
		}
		if p.Side == "red" && to.Y < 5 {
			return false
		}
		if p.Side == "black" && to.Y > 4 {
			return false
		}
		return pieceAt(session, p.X+dx/2, p.Y+dy/2) == nil

	case "advisor":
		dx, dy := to.X-p.X, to.Y-p.Y
		return abs(dx) == 1 && abs(dy) == 1 && inPalace(p.Side, to.X, to.Y)

	case "general":
		dx, dy := to.X-p.X, to.Y-p.Y
		return ((abs(dx) == 1 && dy == 0) || (dx == 0 && abs(dy) == 1)) &&
			inPalace(p.Side, to.X, to.Y)

	case "cannon":
		if from.X != to.X && from.Y != to.Y {
			return false
		}
		// Cannon attacks only by jumping over exactly 1 piece.
		return countBetween(session, from, to) == 1

	case "soldier":
		dx, dy := to.X-p.X, to.Y-p.Y
		fwd := 1
		crossed := p.Y >= 5
		if p.Side == "red" {
			fwd = -1
			crossed = p.Y <= 4
		}
		if !crossed {
			return dx == 0 && dy == fwd
		}
		return (dy == fwd && dx == 0) || (dy == 0 && abs(dx) == 1)
	}
	return false
}

// isInCheck reports whether side's general is currently under attack.
func isInCheck(session *Session, side string) bool {
	// Locate this side's general.
	var gx, gy int
	found := false
	for _, p := range session.Pieces {
		if p.Alive && p.Side == side && p.Kind == "general" {
			gx, gy = p.X, p.Y
			found = true
			break
		}
	}
	if !found {
		return true // general captured — treat as perpetual check
	}

	opp := opponent(side)

	// Check whether any opponent piece attacks the general.
	for _, p := range session.Pieces {
		if !p.Alive || p.Side != opp {
			continue
		}
		if canAttack(session, &p, Cell{X: gx, Y: gy}) {
			return true
		}
	}

	// Flying-general rule: two generals cannot face each other on the same
	// file with no pieces between them.
	for _, p := range session.Pieces {
		if p.Alive && p.Side == opp && p.Kind == "general" {
			if p.X == gx && countBetween(session, Cell{X: gx, Y: gy}, Cell{X: p.X, Y: p.Y}) == 0 {
				return true
			}
			break
		}
	}

	return false
}

// ---------------------------------------------------------------------------
// Legal-move enumeration
// ---------------------------------------------------------------------------

// LegalMoves returns every destination cell that piece p can legally move to
// (including captures) under the full Xiangqi rule set.
func LegalMoves(session *Session, piece *Piece) []Cell {
	var result []Cell
	for y := 0; y < boardHeight; y++ {
		for x := 0; x < boardWidth; x++ {
			to := Cell{X: x, Y: y}
			if x == piece.X && y == piece.Y {
				continue
			}
			target := pieceAt(session, x, y)
			if target != nil && target.Side == piece.Side {
				continue
			}
			var err error
			switch piece.Kind {
			case "chariot":
				err = validateChariot(session, piece, to)
			case "horse":
				err = validateHorse(session, piece, to)
			case "elephant":
				err = validateElephant(session, piece, to)
			case "advisor":
				err = validateAdvisor(session, piece, to)
			case "general":
				err = validateGeneral(session, piece, to)
			case "cannon":
				err = validateCannon(session, piece, to)
			case "soldier":
				err = validateSoldier(session, piece, to)
			}
			if err != nil {
				continue
			}
			sim := simulateMove(session, piece, to)
			if !isInCheck(sim, piece.Side) {
				result = append(result, to)
			}
		}
	}
	return result
}

// HasAnyLegalMove reports whether side has at least one legal move available.
func HasAnyLegalMove(session *Session, side string) bool {
	for i := range session.Pieces {
		p := &session.Pieces[i]
		if !p.Alive || p.Side != side {
			continue
		}
		if len(LegalMoves(session, p)) > 0 {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// Public entry point
// ---------------------------------------------------------------------------

// ValidateMove validates req against the full Xiangqi rule set.
// It returns nil if the move is legal, or a descriptive error otherwise.
func ValidateMove(session *Session, req MoveRequest) error {
	// 1. Find the moving piece.
	var piece *Piece
	for i := range session.Pieces {
		p := &session.Pieces[i]
		if !p.Alive {
			continue
		}
		if req.PieceID != "" && p.ID == req.PieceID {
			piece = p
			break
		}
		if req.PieceID == "" && p.X == req.From.X && p.Y == req.From.Y {
			piece = p
			break
		}
	}
	if piece == nil {
		return fmt.Errorf("không có quân nào tại %s", cellName(req.From))
	}

	// 2. Basic bounds + same-cell check.
	if !inBounds(req.To) {
		return fmt.Errorf("ô %s nằm ngoài bàn cờ", cellName(req.To))
	}
	if piece.X == req.To.X && piece.Y == req.To.Y {
		return fmt.Errorf("quân đang ở tại %s rồi", cellName(req.To))
	}

	// 3. Cannot capture own piece.
	if target := pieceAt(session, req.To.X, req.To.Y); target != nil && target.Side == piece.Side {
		return fmt.Errorf("không thể ăn quân mình tại %s", cellName(req.To))
	}

	// 4. Piece-specific movement rules.
	var err error
	switch piece.Kind {
	case "chariot":
		err = validateChariot(session, piece, req.To)
	case "horse":
		err = validateHorse(session, piece, req.To)
	case "elephant":
		err = validateElephant(session, piece, req.To)
	case "advisor":
		err = validateAdvisor(session, piece, req.To)
	case "general":
		err = validateGeneral(session, piece, req.To)
	case "cannon":
		err = validateCannon(session, piece, req.To)
	case "soldier":
		err = validateSoldier(session, piece, req.To)
	default:
		return fmt.Errorf("loại quân không xác định: %s", piece.Kind)
	}
	if err != nil {
		return err
	}

	// 5. The move must not leave own general in check (including flying general).
	sim := simulateMove(session, piece, req.To)
	if isInCheck(sim, piece.Side) {
		return fmt.Errorf("nước đi này khiến tướng của bạn bị chiếu")
	}

	return nil
}
