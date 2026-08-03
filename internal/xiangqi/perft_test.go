package xiangqi

import (
	"testing"
	"time"
)

// perft counts the leaf nodes of the legal-move tree to the given depth. It is
// the standard way to prove a move generator matches the rules: any error in
// any piece's movement, in blocking, in check detection or in make/unmake shows
// up as a wrong count.
func perft(g *Game, side string, depth int) uint64 {
	moves := g.GenerateMoves(side)
	if depth <= 1 {
		return uint64(len(moves))
	}
	var n uint64
	for _, m := range moves {
		u := g.MakeMove(m.PieceIdx, m.To)
		n += perft(g, Opponent(side), depth-1)
		g.UnmakeMove(u)
	}
	return n
}

// TestPerftInitialPosition checks the generator against the published perft
// values for the standard Xiangqi opening array.
func TestPerftInitialPosition(t *testing.T) {
	cases := []struct {
		depth int
		want  uint64
	}{
		{1, 44},
		{2, 1920},
		{3, 79666},
		{4, 3290240},
	}

	for _, tc := range cases {
		g := NewGame("perft")
		start := time.Now()
		got := perft(g, SideRed, tc.depth)
		if got != tc.want {
			t.Errorf("perft(%d) = %d, want %d", tc.depth, got, tc.want)
		} else {
			t.Logf("perft(%d) = %d in %s", tc.depth, got, time.Since(start).Round(time.Millisecond))
		}
	}
}

// TestMakeUnmakeRestoresPosition proves make/unmake is a perfect inverse,
// including the occupancy index — a corrupted grid would silently break every
// deeper search.
func TestMakeUnmakeRestoresPosition(t *testing.T) {
	g := NewGame("undo")
	before := g.Hash()
	snapshot := append([]Piece(nil), g.Pieces...)
	gridBefore := g.grid

	for _, m := range g.GenerateMoves(SideRed) {
		u := g.MakeMove(m.PieceIdx, m.To)
		for _, m2 := range g.GenerateMoves(SideBlack) {
			u2 := g.MakeMove(m2.PieceIdx, m2.To)
			g.UnmakeMove(u2)
		}
		g.UnmakeMove(u)

		if g.Hash() != before {
			t.Fatalf("hash changed after unmake of %s→%s", m.From.Name(), m.To.Name())
		}
		if g.grid != gridBefore {
			t.Fatalf("occupancy grid corrupted after unmake of %s→%s", m.From.Name(), m.To.Name())
		}
		for i := range snapshot {
			if g.Pieces[i] != snapshot[i] {
				t.Fatalf("piece %s corrupted after unmake of %s→%s: got %+v want %+v",
					snapshot[i].ID, m.From.Name(), m.To.Name(), g.Pieces[i], snapshot[i])
			}
		}
	}
}

func BenchmarkGenerateMoves(b *testing.B) {
	g := NewGame("bench")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		g.GenerateMoves(SideRed)
	}
}

func BenchmarkSearchDepth4(b *testing.B) {
	for i := 0; i < b.N; i++ {
		g := NewGame("bench")
		e := NewEngine(DifficultyNormal, 30*time.Second)
		if _, ok := e.Search(g, SideRed); !ok {
			b.Fatal("no move found")
		}
	}
}
