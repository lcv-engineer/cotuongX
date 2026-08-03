package xiangqi

import (
	"fmt"
	"math/rand"
	"time"
)

// NewGame builds a fresh game in the standard opening position with the human
// on red (moving first, as tradition demands).
func NewGame(id string) *Game {
	now := time.Now().UTC()
	g := &Game{
		ID:          id,
		Status:      StatusWaiting,
		Turn:        ActorPlayer,
		PlayerSide:  SideRed,
		AISide:      SideBlack,
		Difficulty:  DefaultDifficulty,
		CreatedAt:   now,
		UpdatedAt:   now,
		Pieces:      InitialPieces(),
		Moves:       []Move{},
		repetitions: map[uint64]int{},
	}
	g.Rebuild()
	g.repetitions[g.Hash()] = 1
	return g
}

// InitialPieces returns the 32 men of the standard opening array.
func InitialPieces() []Piece {
	pieces := make([]Piece, 0, 32)
	add := func(id, side, kind, label string, x, y int) {
		pieces = append(pieces, Piece{ID: id, Side: side, Kind: kind, Label: label, X: x, Y: y, Alive: true})
	}

	layouts := []struct {
		side    string
		prefix  string
		homeY   int
		cannonY int
		pawnY   int
		labels  map[string]string
	}{
		{SideBlack, "b", 0, 2, 3, map[string]string{
			KindGeneral: "將", KindAdvisor: "士", KindElephant: "象", KindHorse: "馬",
			KindChariot: "車", KindCannon: "砲", KindSoldier: "卒",
		}},
		{SideRed, "r", 9, 7, 6, map[string]string{
			KindGeneral: "帥", KindAdvisor: "仕", KindElephant: "相", KindHorse: "傌",
			KindChariot: "俥", KindCannon: "炮", KindSoldier: "兵",
		}},
	}

	for _, l := range layouts {
		add(l.prefix+"-r1", l.side, KindChariot, l.labels[KindChariot], 0, l.homeY)
		add(l.prefix+"-h1", l.side, KindHorse, l.labels[KindHorse], 1, l.homeY)
		add(l.prefix+"-e1", l.side, KindElephant, l.labels[KindElephant], 2, l.homeY)
		add(l.prefix+"-a1", l.side, KindAdvisor, l.labels[KindAdvisor], 3, l.homeY)
		add(l.prefix+"-g", l.side, KindGeneral, l.labels[KindGeneral], 4, l.homeY)
		add(l.prefix+"-a2", l.side, KindAdvisor, l.labels[KindAdvisor], 5, l.homeY)
		add(l.prefix+"-e2", l.side, KindElephant, l.labels[KindElephant], 6, l.homeY)
		add(l.prefix+"-h2", l.side, KindHorse, l.labels[KindHorse], 7, l.homeY)
		add(l.prefix+"-r2", l.side, KindChariot, l.labels[KindChariot], 8, l.homeY)
		add(l.prefix+"-c1", l.side, KindCannon, l.labels[KindCannon], 1, l.cannonY)
		add(l.prefix+"-c2", l.side, KindCannon, l.labels[KindCannon], 7, l.cannonY)
		for i, x := range []int{0, 2, 4, 6, 8} {
			add(fmt.Sprintf("%s-s%d", l.prefix, i+1), l.side, KindSoldier, l.labels[KindSoldier], x, l.pawnY)
		}
	}
	return pieces
}

// Rebuild recomputes the occupancy index from Pieces. It must be called after
// any mutation that bypasses MakeMove — in practice after decoding a Game from
// storage or constructing one in a test.
func (g *Game) Rebuild() {
	for y := range g.grid {
		for x := range g.grid[y] {
			g.grid[y][x] = 0
		}
	}
	for i := range g.Pieces {
		p := &g.Pieces[i]
		if !p.Alive {
			continue
		}
		if (Cell{X: p.X, Y: p.Y}).InBounds() {
			g.grid[p.Y][p.X] = i + 1
		}
	}
	if g.repetitions == nil {
		g.repetitions = map[uint64]int{}
	}
}

// PieceIndexAt returns the index into Pieces of the live piece on (x, y), or -1.
func (g *Game) PieceIndexAt(x, y int) int {
	if x < 0 || x >= BoardWidth || y < 0 || y >= BoardHeight {
		return -1
	}
	return g.grid[y][x] - 1
}

// PieceAt returns the live piece on (x, y), or nil when the square is empty.
func (g *Game) PieceAt(x, y int) *Piece {
	if i := g.PieceIndexAt(x, y); i >= 0 {
		return &g.Pieces[i]
	}
	return nil
}

// FindPiece returns the index of the live piece with the given ID, or -1.
func (g *Game) FindPiece(id string) int {
	for i := range g.Pieces {
		if g.Pieces[i].Alive && g.Pieces[i].ID == id {
			return i
		}
	}
	return -1
}

// GeneralOf returns the index of side's general, or -1 if it has been captured.
func (g *Game) GeneralOf(side string) int {
	for i := range g.Pieces {
		p := &g.Pieces[i]
		if p.Alive && p.Side == side && p.Kind == KindGeneral {
			return i
		}
	}
	return -1
}

// Clone returns a deep copy safe to hand to another goroutine.
func (g *Game) Clone() *Game {
	c := *g
	c.Pieces = append([]Piece(nil), g.Pieces...)
	c.Moves = append([]Move(nil), g.Moves...)
	if c.Moves == nil {
		c.Moves = []Move{}
	}
	if g.LastMove != nil {
		last := *g.LastMove
		last.Path = append([]Cell(nil), g.LastMove.Path...)
		c.LastMove = &last
	}
	c.repetitions = make(map[uint64]int, len(g.repetitions))
	for k, v := range g.repetitions {
		c.repetitions[k] = v
	}
	return &c
}

// ---------------------------------------------------------------------------
// Make / unmake — the search engine's hot path
// ---------------------------------------------------------------------------

// Undo captures everything needed to reverse a MakeMove.
type Undo struct {
	pieceIdx    int
	from        Cell
	to          Cell
	capturedIdx int
}

// MakeMove moves Pieces[pieceIdx] to `to`, capturing whatever is there. It does
// NOT validate legality and does NOT touch turn, history or status — it exists
// purely so the search can walk the tree without allocating. Pair every call
// with UnmakeMove.
func (g *Game) MakeMove(pieceIdx int, to Cell) Undo {
	p := &g.Pieces[pieceIdx]
	u := Undo{pieceIdx: pieceIdx, from: Cell{X: p.X, Y: p.Y}, to: to, capturedIdx: -1}

	if victim := g.PieceIndexAt(to.X, to.Y); victim >= 0 && victim != pieceIdx {
		g.Pieces[victim].Alive = false
		u.capturedIdx = victim
	}

	g.grid[p.Y][p.X] = 0
	p.X, p.Y = to.X, to.Y
	g.grid[to.Y][to.X] = pieceIdx + 1
	return u
}

// UnmakeMove reverses a MakeMove.
func (g *Game) UnmakeMove(u Undo) {
	p := &g.Pieces[u.pieceIdx]
	g.grid[p.Y][p.X] = 0
	p.X, p.Y = u.from.X, u.from.Y
	g.grid[u.from.Y][u.from.X] = u.pieceIdx + 1

	if u.capturedIdx >= 0 {
		v := &g.Pieces[u.capturedIdx]
		v.Alive = true
		g.grid[v.Y][v.X] = u.capturedIdx + 1
	}
}

// ---------------------------------------------------------------------------
// Zobrist hashing — backs the repetition draw rule and the search's TT
// ---------------------------------------------------------------------------

var (
	zobristPiece [32][BoardHeight][BoardWidth]uint64
	zobristTurn  uint64
)

func init() {
	// Fixed seed: hashes must be stable across restarts so a persisted game
	// keeps its repetition history.
	r := rand.New(rand.NewSource(0x5169616E677169))
	for i := range zobristPiece {
		for y := range zobristPiece[i] {
			for x := range zobristPiece[i][y] {
				zobristPiece[i][y][x] = r.Uint64()
			}
		}
	}
	zobristTurn = r.Uint64()
}

// Hash returns a Zobrist hash of the position including side to move.
func (g *Game) Hash() uint64 {
	var h uint64
	for i := range g.Pieces {
		p := &g.Pieces[i]
		if !p.Alive || i >= len(zobristPiece) {
			continue
		}
		h ^= zobristPiece[i][p.Y][p.X]
	}
	if g.TurnSide() == SideBlack {
		h ^= zobristTurn
	}
	return h
}

// PlanPath expands a move into the sequence of squares the gantry should travel
// through. Sliding pieces walk their file then their rank; leapers (horse,
// elephant) get a two-leg dog-leg so the magnet never crosses an occupied point.
func PlanPath(g *Game, pieceIdx int, from, to Cell) []Cell {
	kind := ""
	if pieceIdx >= 0 && pieceIdx < len(g.Pieces) {
		kind = g.Pieces[pieceIdx].Kind
	}

	switch kind {
	case KindHorse:
		// Move along the long axis first, then the short one.
		dx, dy := to.X-from.X, to.Y-from.Y
		if abs(dy) == 2 {
			return []Cell{from, {X: from.X, Y: from.Y + dy/2}, {X: to.X, Y: from.Y + dy/2}, to}
		}
		return []Cell{from, {X: from.X + dx/2, Y: from.Y}, {X: from.X + dx/2, Y: to.Y}, to}
	case KindElephant, KindAdvisor:
		// Diagonal: step through the midpoint of the diagonal.
		return []Cell{from, {X: (from.X + to.X) / 2, Y: (from.Y + to.Y) / 2}, to}
	}

	path := []Cell{from}
	x, y := from.X, from.Y
	for x != to.X {
		x += sign(to.X - x)
		path = append(path, Cell{X: x, Y: y})
	}
	for y != to.Y {
		y += sign(to.Y - y)
		path = append(path, Cell{X: x, Y: y})
	}
	if len(path) == 1 {
		path = append(path, to)
	}
	return path
}

func sign(n int) int {
	switch {
	case n > 0:
		return 1
	case n < 0:
		return -1
	}
	return 0
}
