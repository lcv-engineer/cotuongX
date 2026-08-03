package xiangqi

import (
	"math/rand"
	"testing"
	"time"
)

// testEngine builds an engine with a deterministic tie-breaker so a failure is
// reproducible rather than intermittent.
func testEngine(depth int) *Engine {
	e := NewEngine(depth, 10*time.Second)
	e.Rand = rand.New(rand.NewSource(1))
	return e
}

func TestEngineFindsMateInOne(t *testing.T) {
	// Same back-rank position as TestDetectsCheckmate: A6→A10 is mate.
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideRed, KindChariot, 0, 5},
		spec{SideRed, KindChariot, 8, 1},
		spec{SideBlack, KindGeneral, 4, 0},
		spec{SideBlack, KindSoldier, 4, 5},
	)

	res, ok := testEngine(DifficultyEasy).Search(g, SideRed)
	if !ok {
		t.Fatal("engine reported no legal move")
	}
	if res.Move.From != (Cell{X: 0, Y: 5}) || res.Move.To != (Cell{X: 0, Y: 0}) {
		t.Fatalf("engine played %s→%s, want A6→A10 (mate in one)",
			res.Move.From.Name(), res.Move.To.Name())
	}
	if res.Score < mateScore-100 {
		t.Fatalf("mate scored %d, expected a mate score", res.Score)
	}
}

func TestEngineTakesAFreePiece(t *testing.T) {
	// The black chariot on A6 is undefended and en prise to the red chariot on
	// A1. Any engine worth the name takes it.
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideRed, KindChariot, 0, 9},
		spec{SideBlack, KindGeneral, 5, 0},
		spec{SideBlack, KindChariot, 0, 5},
		spec{SideBlack, KindSoldier, 8, 4},
	)

	res, ok := testEngine(DifficultyEasy).Search(g, SideRed)
	if !ok {
		t.Fatal("engine reported no legal move")
	}
	if res.Move.To != (Cell{X: 0, Y: 5}) {
		t.Fatalf("engine played %s→%s instead of capturing the chariot on A6",
			res.Move.From.Name(), res.Move.To.Name())
	}
}

func TestEngineAvoidsHangingItsOwnPiece(t *testing.T) {
	// Red's chariot on E5 is safe where it stands. Stepping to A5 would put it
	// en prise to the black chariot on A1 for nothing; a depth-2 search sees the
	// recapture and declines.
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideRed, KindChariot, 4, 5},
		spec{SideBlack, KindGeneral, 5, 0},
		spec{SideBlack, KindChariot, 0, 0},
	)

	res, ok := testEngine(DifficultyEasy).Search(g, SideRed)
	if !ok {
		t.Fatal("engine reported no legal move")
	}
	// A5 is the only square on rank 5 the black chariot covers from A1.
	if res.Move.To == (Cell{X: 0, Y: 5}) {
		t.Fatal("engine hung its chariot on A5")
	}
}

func TestEngineReportsNoMoveWhenMated(t *testing.T) {
	g := build(t, ActorAI,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideRed, KindChariot, 0, 0},
		spec{SideRed, KindChariot, 8, 1},
		spec{SideBlack, KindGeneral, 4, 0},
		spec{SideBlack, KindSoldier, 4, 5},
	)
	if g.HasLegalMove(SideBlack) {
		t.Skip("fixture is not mate; nothing to assert")
	}
	if _, ok := testEngine(DifficultyEasy).Search(g, SideBlack); ok {
		t.Fatal("engine returned a move from a mated position")
	}
}

func TestRandomDifficultyStillPlaysLegalMoves(t *testing.T) {
	g := NewGame("random")
	e := testEngine(DifficultyRandom)
	for i := 0; i < 20; i++ {
		side := g.TurnSide()
		res, ok := e.Search(g, side)
		if !ok {
			break
		}
		req := MoveRequest{
			Actor:   g.ActorForSide(side),
			PieceID: g.Pieces[res.Move.PieceIdx].ID,
			To:      res.Move.To,
		}
		if _, err := ApplyMove(g, req); err != nil {
			t.Fatalf("ply %d: engine produced an illegal move %s→%s: %v",
				i, res.Move.From.Name(), res.Move.To.Name(), err)
		}
	}
}

func TestSearchRestoresThePosition(t *testing.T) {
	// Search makes and unmakes thousands of moves on the caller's game. If it
	// leaked a single one, every subsequent request on that session would be
	// served from a corrupted board.
	g := NewGame("restore")
	before := g.Hash()
	snapshot := append([]Piece(nil), g.Pieces...)

	if _, ok := testEngine(DifficultyEasy).Search(g, SideRed); !ok {
		t.Fatal("engine reported no legal move")
	}

	if g.Hash() != before {
		t.Fatal("search left the position altered")
	}
	for i := range snapshot {
		if g.Pieces[i] != snapshot[i] {
			t.Fatalf("piece %s altered by search: got %+v want %+v",
				snapshot[i].ID, g.Pieces[i], snapshot[i])
		}
	}
}

func TestSearchRespectsTimeBudget(t *testing.T) {
	g := NewGame("budget")
	e := NewEngine(MaxDifficulty, 150*time.Millisecond)

	start := time.Now()
	res, ok := e.Search(g, SideRed)
	elapsed := time.Since(start)

	if !ok {
		t.Fatal("engine reported no legal move")
	}

	// The real assertion is that the search was cut short rather than running
	// the full depth: an unbounded depth-8 search from the opening array takes
	// minutes.
	if res.Depth >= MaxDifficulty {
		t.Fatalf("search completed depth %d, so the budget was never enforced", res.Depth)
	}
	// The clock is only read every deadlineCheckInterval nodes, and the race
	// detector slows node throughput by more than an order of magnitude, so the
	// wall-clock ceiling is deliberately loose. It still fails loudly if the
	// deadline check is skipped altogether, which is the bug this guards.
	if elapsed > 20*time.Second {
		t.Fatalf("search ran for %s despite a 150ms budget", elapsed)
	}
	if res.Move.From == res.Move.To {
		t.Fatal("aborted search returned a degenerate move")
	}
}

func TestEvaluateIsSymmetric(t *testing.T) {
	g := NewGame("eval")
	if red, black := Evaluate(g, SideRed), Evaluate(g, SideBlack); red != -black {
		t.Fatalf("evaluation is not zero-sum: red=%d black=%d", red, black)
	}
	if got := Evaluate(g, SideRed); got != 0 {
		t.Fatalf("the symmetric opening array should evaluate to 0, got %d", got)
	}
}
