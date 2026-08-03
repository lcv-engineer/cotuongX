package xiangqi

import "fmt"

// InPalace reports whether (x, y) lies inside side's 3×3 palace.
//
//	Red palace:   x ∈ [3,5], y ∈ [7,9]
//	Black palace: x ∈ [3,5], y ∈ [0,2]
func InPalace(side string, x, y int) bool {
	if x < 3 || x > 5 {
		return false
	}
	if side == SideRed {
		return y >= 7 && y <= 9
	}
	return y >= 0 && y <= 2
}

// crossedRiver reports whether a soldier of `side` standing on rank y has
// crossed into enemy territory.
func crossedRiver(side string, y int) bool {
	if side == SideRed {
		return y <= 4
	}
	return y >= 5
}

// forward is the rank delta of a one-step advance for `side`.
func forward(side string) int {
	if side == SideRed {
		return -1
	}
	return 1
}

// countBetween counts occupied points strictly between two cells sharing a rank
// or file. It returns 0 for cells that share neither.
func (g *Game) countBetween(from, to Cell) int {
	n := 0
	switch {
	case from.X == to.X:
		lo, hi := from.Y+1, to.Y-1
		if from.Y > to.Y {
			lo, hi = to.Y+1, from.Y-1
		}
		for y := lo; y <= hi; y++ {
			if g.grid[y][from.X] != 0 {
				n++
			}
		}
	case from.Y == to.Y:
		lo, hi := from.X+1, to.X-1
		if from.X > to.X {
			lo, hi = to.X+1, from.X-1
		}
		for x := lo; x <= hi; x++ {
			if g.grid[from.Y][x] != 0 {
				n++
			}
		}
	}
	return n
}

// ---------------------------------------------------------------------------
// Per-kind movement rules
//
// CanMove is the fast, boolean form used by move generation and check
// detection. checkMove wraps it with a human-readable Vietnamese diagnostic for
// the API. Both assume the caller has already verified bounds and that the
// destination does not hold a friendly piece.
// ---------------------------------------------------------------------------

// CanMove reports whether p's movement pattern permits a move to `to`,
// ignoring whether the move would expose its own general.
func (g *Game) CanMove(p *Piece, to Cell) bool {
	from := p.Cell()
	dx, dy := to.X-from.X, to.Y-from.Y

	switch p.Kind {
	case KindChariot:
		return (dx == 0) != (dy == 0) && g.countBetween(from, to) == 0

	case KindHorse:
		if !((abs(dx) == 1 && abs(dy) == 2) || (abs(dx) == 2 && abs(dy) == 1)) {
			return false
		}
		leg := horseLeg(from, to)
		return g.grid[leg.Y][leg.X] == 0

	case KindElephant:
		if abs(dx) != 2 || abs(dy) != 2 {
			return false
		}
		if crossedRiver(p.Side, to.Y) {
			return false // the elephant may never cross the river
		}
		return g.grid[from.Y+dy/2][from.X+dx/2] == 0

	case KindAdvisor:
		return abs(dx) == 1 && abs(dy) == 1 && InPalace(p.Side, to.X, to.Y)

	case KindGeneral:
		return ((abs(dx) == 1 && dy == 0) || (dx == 0 && abs(dy) == 1)) &&
			InPalace(p.Side, to.X, to.Y)

	case KindCannon:
		if (dx == 0) == (dy == 0) {
			return false
		}
		screens := g.countBetween(from, to)
		if g.grid[to.Y][to.X] != 0 {
			return screens == 1 // capture: hop exactly one screen
		}
		return screens == 0 // quiet move: path must be clear

	case KindSoldier:
		fwd := forward(p.Side)
		if !crossedRiver(p.Side, from.Y) {
			return dx == 0 && dy == fwd
		}
		return (dx == 0 && dy == fwd) || (dy == 0 && abs(dx) == 1)
	}
	return false
}

// horseLeg returns the "chân mã" square: the first step along whichever axis
// the horse travels two points. A piece standing there blocks the move.
func horseLeg(from, to Cell) Cell {
	dx, dy := to.X-from.X, to.Y-from.Y
	if abs(dx) == 2 {
		return Cell{X: from.X + sign(dx), Y: from.Y}
	}
	return Cell{X: from.X, Y: from.Y + sign(dy)}
}

// checkMove returns nil when the move is pattern-legal, or a descriptive error.
func (g *Game) checkMove(p *Piece, to Cell) error {
	if g.CanMove(p, to) {
		return nil
	}
	from := p.Cell()
	dx, dy := to.X-from.X, to.Y-from.Y

	switch p.Kind {
	case KindChariot:
		if (dx == 0) == (dy == 0) {
			return fmt.Errorf("xe phải đi thẳng hàng hoặc thẳng cột")
		}
		return fmt.Errorf("đường đi của xe bị chắn")

	case KindHorse:
		if !((abs(dx) == 1 && abs(dy) == 2) || (abs(dx) == 2 && abs(dy) == 1)) {
			return fmt.Errorf("mã phải đi theo hình chữ L (1+2 hoặc 2+1 ô)")
		}
		return fmt.Errorf("chân mã bị chặn tại %s", horseLeg(from, to).Name())

	case KindElephant:
		if abs(dx) != 2 || abs(dy) != 2 {
			return fmt.Errorf("tượng phải đi chéo đúng 2 ô")
		}
		if crossedRiver(p.Side, to.Y) {
			return fmt.Errorf("tượng không được qua sông")
		}
		return fmt.Errorf("mắt tượng bị chặn tại %s", Cell{X: from.X + dx/2, Y: from.Y + dy/2}.Name())

	case KindAdvisor:
		if abs(dx) != 1 || abs(dy) != 1 {
			return fmt.Errorf("sĩ phải đi chéo 1 ô")
		}
		return fmt.Errorf("sĩ phải ở trong cung")

	case KindGeneral:
		if !((abs(dx) == 1 && dy == 0) || (dx == 0 && abs(dy) == 1)) {
			return fmt.Errorf("tướng phải đi thẳng 1 ô")
		}
		return fmt.Errorf("tướng phải ở trong cung")

	case KindCannon:
		if (dx == 0) == (dy == 0) {
			return fmt.Errorf("pháo phải đi thẳng hàng hoặc thẳng cột")
		}
		if g.grid[to.Y][to.X] != 0 {
			return fmt.Errorf("pháo phải nhảy qua đúng 1 quân khi ăn")
		}
		return fmt.Errorf("pháo không được nhảy qua quân khi không ăn")

	case KindSoldier:
		if !crossedRiver(p.Side, from.Y) {
			return fmt.Errorf("tốt chưa qua sông chỉ được tiến thẳng 1 ô")
		}
		return fmt.Errorf("tốt đã qua sông có thể tiến hoặc đi ngang, không được lùi")
	}
	return fmt.Errorf("loại quân không xác định: %s", p.Kind)
}

// ---------------------------------------------------------------------------
// Check detection
// ---------------------------------------------------------------------------

// InCheck reports whether side's general is currently attacked, including by
// the flying-general rule.
func (g *Game) InCheck(side string) bool {
	gi := g.GeneralOf(side)
	if gi < 0 {
		return true // general already captured — treat as lost
	}
	target := g.Pieces[gi].Cell()
	opp := Opponent(side)

	for i := range g.Pieces {
		p := &g.Pieces[i]
		if !p.Alive || p.Side != opp {
			continue
		}
		if p.Kind == KindGeneral {
			// Flying general: the two generals may not face each other down an
			// otherwise empty file.
			if p.X == target.X && g.countBetween(target, p.Cell()) == 0 {
				return true
			}
			continue
		}
		if g.CanMove(p, target) {
			return true
		}
	}
	return false
}

// IsLegal reports whether moving Pieces[pieceIdx] to `to` is fully legal: the
// pattern permits it, the destination is not friendly-occupied, and the mover's
// general is not left in check.
func (g *Game) IsLegal(pieceIdx int, to Cell) bool {
	p := &g.Pieces[pieceIdx]
	if !p.Alive || !to.InBounds() || (p.X == to.X && p.Y == to.Y) {
		return false
	}
	if v := g.PieceIndexAt(to.X, to.Y); v >= 0 && g.Pieces[v].Side == p.Side {
		return false
	}
	if !g.CanMove(p, to) {
		return false
	}
	u := g.MakeMove(pieceIdx, to)
	safe := !g.InCheck(g.Pieces[pieceIdx].Side)
	g.UnmakeMove(u)
	return safe
}

// ---------------------------------------------------------------------------
// Move generation
// ---------------------------------------------------------------------------

// Candidate is a generated legal move.
type Candidate struct {
	PieceIdx int
	From     Cell
	To       Cell
	Capture  bool
}

// destinations appends every pattern-reachable square for a piece. Generating
// per-kind rather than scanning all 90 points is what makes the search viable.
func (g *Game) destinations(p *Piece, out []Cell) []Cell {
	x, y := p.X, p.Y
	push := func(nx, ny int) {
		if nx >= 0 && nx < BoardWidth && ny >= 0 && ny < BoardHeight {
			out = append(out, Cell{X: nx, Y: ny})
		}
	}

	switch p.Kind {
	case KindChariot:
		// Slide until blocked; the blocking square itself is a capture target
		// (friendly captures are filtered later by IsLegal).
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			for nx, ny := x+d[0], y+d[1]; nx >= 0 && nx < BoardWidth && ny >= 0 && ny < BoardHeight; nx, ny = nx+d[0], ny+d[1] {
				out = append(out, Cell{X: nx, Y: ny})
				if g.grid[ny][nx] != 0 {
					break
				}
			}
		}

	case KindCannon:
		// Quiet moves up to the screen, then exactly one capture beyond it.
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			screened := false
			for nx, ny := x+d[0], y+d[1]; nx >= 0 && nx < BoardWidth && ny >= 0 && ny < BoardHeight; nx, ny = nx+d[0], ny+d[1] {
				occupied := g.grid[ny][nx] != 0
				if !screened {
					if occupied {
						screened = true
					} else {
						out = append(out, Cell{X: nx, Y: ny})
					}
					continue
				}
				if occupied {
					out = append(out, Cell{X: nx, Y: ny})
					break
				}
			}
		}

	case KindHorse:
		for _, d := range [8][2]int{{1, 2}, {2, 1}, {-1, 2}, {-2, 1}, {1, -2}, {2, -1}, {-1, -2}, {-2, -1}} {
			push(x+d[0], y+d[1])
		}

	case KindElephant:
		for _, d := range [4][2]int{{2, 2}, {2, -2}, {-2, 2}, {-2, -2}} {
			push(x+d[0], y+d[1])
		}

	case KindAdvisor:
		for _, d := range [4][2]int{{1, 1}, {1, -1}, {-1, 1}, {-1, -1}} {
			push(x+d[0], y+d[1])
		}

	case KindGeneral:
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			push(x+d[0], y+d[1])
		}

	case KindSoldier:
		fwd := forward(p.Side)
		push(x, y+fwd)
		if crossedRiver(p.Side, y) {
			push(x-1, y)
			push(x+1, y)
		}
	}
	return out
}

// LegalMoves returns every legal destination for the piece with the given ID.
// The result is never nil, so it marshals as [] rather than null.
func (g *Game) LegalMoves(pieceID string) []Cell {
	out := []Cell{}
	idx := g.FindPiece(pieceID)
	if idx < 0 {
		return out
	}
	buf := g.destinations(&g.Pieces[idx], nil)
	for _, to := range buf {
		if g.IsLegal(idx, to) {
			out = append(out, to)
		}
	}
	return out
}

// GenerateMoves returns every legal move for `side`, captures first so the
// alpha-beta search gets useful move ordering for free.
func (g *Game) GenerateMoves(side string) []Candidate {
	var captures, quiet []Candidate
	var buf []Cell
	for i := range g.Pieces {
		p := &g.Pieces[i]
		if !p.Alive || p.Side != side {
			continue
		}
		from := p.Cell()
		buf = g.destinations(p, buf[:0])
		for _, to := range buf {
			if !g.IsLegal(i, to) {
				continue
			}
			c := Candidate{PieceIdx: i, From: from, To: to}
			if v := g.PieceIndexAt(to.X, to.Y); v >= 0 {
				c.Capture = true
				captures = append(captures, c)
			} else {
				quiet = append(quiet, c)
			}
		}
	}
	return append(captures, quiet...)
}

// HasLegalMove reports whether `side` has at least one legal move. It short-
// circuits, so it is much cheaper than len(GenerateMoves(side)) > 0.
func (g *Game) HasLegalMove(side string) bool {
	var buf []Cell
	for i := range g.Pieces {
		p := &g.Pieces[i]
		if !p.Alive || p.Side != side {
			continue
		}
		buf = g.destinations(p, buf[:0])
		for _, to := range buf {
			if g.IsLegal(i, to) {
				return true
			}
		}
	}
	return false
}
