package xiangqi

import (
	"math/rand"
	"time"
)

// Difficulty levels. Difficulty is the nominal search depth in plies; level 0
// keeps the old random-mover behaviour, which is useful for smoke-testing the
// hardware without waiting on a search.
const (
	DifficultyRandom = 0
	DifficultyEasy   = 2
	DifficultyNormal = 4
	DifficultyHard   = 6

	DefaultDifficulty = DifficultyNormal
	MaxDifficulty     = 8
)

// Evaluation bounds. mateScore is comfortably larger than any material sum, so
// a forced mate always outranks material gain.
const (
	mateScore = 1 << 20
	infinity  = 1 << 24
)

// materialValue is the base worth of each kind in centipawn-equivalent units.
// Chariot > Cannon > Horse reflects standard Xiangqi practice; the cannon is
// strong early while the board is crowded with screens.
var materialValue = map[string]int{
	KindGeneral:  6000,
	KindChariot:  900,
	KindCannon:   450,
	KindHorse:    400,
	KindAdvisor:  200,
	KindElephant: 200,
	KindSoldier:  100,
}

// soldierBonus rewards a soldier for crossing the river and pushing on, indexed
// by how many ranks it has advanced into enemy territory.
var soldierBonus = [5]int{0, 60, 90, 110, 120}

// centreBonus nudges pieces toward the central files, where they influence more
// of the board. Indexed by file (x).
var centreBonus = [BoardWidth]int{0, 4, 8, 12, 16, 12, 8, 4, 0}

// Evaluate scores the position from `side`'s point of view: positive is good
// for `side`. It is intentionally cheap — material, soldier advancement, a
// small centralisation term and mobility.
func Evaluate(g *Game, side string) int {
	score := 0
	for i := range g.Pieces {
		p := &g.Pieces[i]
		if !p.Alive {
			continue
		}

		v := materialValue[p.Kind]
		switch p.Kind {
		case KindSoldier:
			if crossedRiver(p.Side, p.Y) {
				advance := p.Y - 5
				if p.Side == SideRed {
					advance = 4 - p.Y
				}
				if advance < 0 {
					advance = 0
				}
				if advance > 4 {
					advance = 4
				}
				v += soldierBonus[advance]
			}
		case KindChariot, KindCannon, KindHorse:
			v += centreBonus[p.X]
		}

		if p.Side == side {
			score += v
		} else {
			score -= v
		}
	}
	return score
}

// Engine picks moves for the AI seat.
type Engine struct {
	// Depth is the nominal search depth in plies (see the Difficulty constants).
	Depth int
	// Budget caps how long Search may run. Iterative deepening returns the best
	// move from the deepest fully-completed iteration when the budget expires.
	Budget time.Duration
	// Rand supplies tie-breaking randomness so the AI does not replay the same
	// game every time. Nil means use the global source.
	Rand *rand.Rand

	nodes    int
	checkIn  int
	deadline time.Time
	aborted  bool
}

// deadlineCheckInterval is how many nodes pass between clock reads. Calling
// time.Now on every node would dominate the search; too rarely and the budget
// overshoots badly on a slow machine.
const deadlineCheckInterval = 512

// outOfTime reports whether the search must stop, reading the clock only once
// every deadlineCheckInterval nodes.
//
// This is a countdown rather than `nodes % N == 0` because both negamax and
// quiesce increment the node counter: a modulo test in only one of them can be
// stepped over entirely, and then the budget is never enforced at all.
func (e *Engine) outOfTime() bool {
	if e.aborted {
		return true
	}
	e.checkIn--
	if e.checkIn > 0 {
		return false
	}
	e.checkIn = deadlineCheckInterval
	if time.Now().After(e.deadline) {
		e.aborted = true
	}
	return e.aborted
}

// NewEngine returns an engine configured for the given difficulty.
func NewEngine(difficulty int, budget time.Duration) *Engine {
	if difficulty < 0 {
		difficulty = 0
	}
	if difficulty > MaxDifficulty {
		difficulty = MaxDifficulty
	}
	if budget <= 0 {
		budget = 2 * time.Second
	}
	return &Engine{Depth: difficulty, Budget: budget}
}

// Result describes the engine's chosen move.
type Result struct {
	Move  Candidate
	Score int
	Depth int
	Nodes int
	Took  time.Duration
}

// shuffleKeepingCapturesFirst randomises move order inside the capture group
// and inside the quiet group, leaving the captures-first split intact so the
// search keeps its move ordering.
func (e *Engine) shuffleKeepingCapturesFirst(moves []Candidate) {
	split := len(moves)
	for i, m := range moves {
		if !m.Capture {
			split = i
			break
		}
	}
	e.shuffle(moves[:split])
	e.shuffle(moves[split:])
}

func (e *Engine) shuffle(moves []Candidate) {
	for i := len(moves) - 1; i > 0; i-- {
		j := e.intn(i + 1)
		moves[i], moves[j] = moves[j], moves[i]
	}
}

func (e *Engine) intn(n int) int {
	if e.Rand != nil {
		return e.Rand.Intn(n)
	}
	return rand.Intn(n)
}

// Search returns the engine's preferred move for `side`. ok is false when the
// side has no legal move at all (i.e. the game is over).
//
// The caller must not mutate g concurrently; Search makes and unmakes moves on
// g in place and restores it exactly before returning.
func (e *Engine) Search(g *Game, side string) (Result, bool) {
	start := time.Now()
	e.nodes = 0
	e.checkIn = deadlineCheckInterval
	e.aborted = false
	e.deadline = start.Add(e.Budget)

	moves := g.GenerateMoves(side)
	if len(moves) == 0 {
		return Result{}, false
	}

	// Level 0 keeps the original random-mover behaviour for hardware smoke tests.
	if e.Depth <= 0 {
		pick := moves[e.intn(len(moves))]
		return Result{Move: pick, Depth: 0, Nodes: len(moves), Took: time.Since(start)}, true
	}

	// Randomise the order so that equally-good moves are effectively chosen at
	// random. This has to happen here rather than by detecting ties during the
	// search: with a narrowed alpha-beta window an inferior move can *return*
	// the current best score as an upper bound, so comparing scores for
	// equality cannot distinguish a real tie from a fail-low bound.
	e.shuffleKeepingCapturesFirst(moves)

	best := moves[0]
	bestScore := -infinity
	completed := 0

	// Iterative deepening: each iteration is cheap relative to the next, and it
	// guarantees a usable move if the time budget runs out mid-search.
	for depth := 1; depth <= e.Depth; depth++ {
		iterBest := moves[0]
		iterScore := -infinity

		for _, m := range moves {
			u := g.MakeMove(m.PieceIdx, m.To)
			// alpha = iterScore, beta = +infinity, expressed from the child's
			// point of view. A move that fails low returns an upper bound, which
			// is why only a strict improvement may replace the best move.
			score := -e.negamax(g, Opponent(side), depth-1, -infinity, -iterScore)
			g.UnmakeMove(u)

			if e.aborted {
				break
			}
			if score > iterScore {
				iterScore, iterBest = score, m
			}
		}

		if e.aborted {
			break
		}
		best, bestScore, completed = iterBest, iterScore, depth

		// Move the best move to the front so the next, deeper iteration gets a
		// tight alpha window immediately.
		for i := range moves {
			if moves[i] == best {
				moves[0], moves[i] = moves[i], moves[0]
				break
			}
		}

		if bestScore >= mateScore-100 {
			break // forced mate found; deeper search cannot improve on it
		}
	}

	return Result{
		Move:  best,
		Score: bestScore,
		Depth: completed,
		Nodes: e.nodes,
		Took:  time.Since(start),
	}, true
}

// negamax is a standard fail-soft alpha-beta search returning the score from
// `side`'s point of view.
func (e *Engine) negamax(g *Game, side string, depth, alpha, beta int) int {
	e.nodes++
	if e.outOfTime() {
		return 0
	}

	moves := g.GenerateMoves(side)
	if len(moves) == 0 {
		// No legal move loses in Xiangqi, in check or not. Subtracting depth
		// makes the engine prefer mating sooner and being mated later.
		return -mateScore + (e.Depth - depth)
	}
	if depth <= 0 {
		return e.quiesce(g, side, alpha, beta, 4)
	}

	best := -infinity
	for _, m := range moves {
		u := g.MakeMove(m.PieceIdx, m.To)
		score := -e.negamax(g, Opponent(side), depth-1, -beta, -alpha)
		g.UnmakeMove(u)

		if e.aborted {
			return best
		}
		if score > best {
			best = score
		}
		if best > alpha {
			alpha = best
		}
		if alpha >= beta {
			break // opponent has a better alternative earlier in the tree
		}
	}
	return best
}

// quiesce extends the search through capture sequences only, so the engine is
// not fooled by a horizon that falls in the middle of an exchange.
func (e *Engine) quiesce(g *Game, side string, alpha, beta, depth int) int {
	e.nodes++
	stand := Evaluate(g, side)
	if depth <= 0 || stand >= beta || e.outOfTime() {
		return stand
	}
	if stand > alpha {
		alpha = stand
	}

	for _, m := range g.GenerateMoves(side) {
		if !m.Capture {
			break // GenerateMoves orders captures first, so the rest are quiet
		}
		u := g.MakeMove(m.PieceIdx, m.To)
		score := -e.quiesce(g, Opponent(side), -beta, -alpha, depth-1)
		g.UnmakeMove(u)

		if e.aborted {
			break
		}
		if score >= beta {
			return score
		}
		if score > alpha {
			alpha = score
		}
	}
	return alpha
}
