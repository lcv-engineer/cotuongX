package xiangqi

import (
	"errors"
	"fmt"
	"testing"
)

// spec describes one piece when building a custom test position.
type spec struct {
	side string
	kind string
	x, y int
}

// build assembles a Game from an explicit piece list. Both generals are
// required: almost every rule in Xiangqi is defined relative to them.
func build(t *testing.T, turn string, specs ...spec) *Game {
	t.Helper()

	g := &Game{
		ID:          "test",
		Status:      StatusPlaying,
		Turn:        turn,
		PlayerSide:  SideRed,
		AISide:      SideBlack,
		Difficulty:  DifficultyRandom,
		Moves:       []Move{},
		repetitions: map[uint64]int{},
	}
	counts := map[string]int{}
	for _, s := range specs {
		counts[s.side+s.kind]++
		g.Pieces = append(g.Pieces, Piece{
			ID:    fmt.Sprintf("%s-%s-%d", s.side[:1], s.kind[:2], counts[s.side+s.kind]),
			Side:  s.side,
			Kind:  s.kind,
			Label: s.kind[:1],
			X:     s.x, Y: s.y,
			Alive: true,
		})
	}
	g.Rebuild()

	for _, side := range []string{SideRed, SideBlack} {
		if g.GeneralOf(side) < 0 {
			t.Fatalf("test position is missing the %s general", side)
		}
	}
	return g
}

// at returns the ID of the piece standing on a square, failing the test if the
// square is empty.
func at(t *testing.T, g *Game, x, y int) string {
	t.Helper()
	p := g.PieceAt(x, y)
	if p == nil {
		t.Fatalf("no piece at %s", Cell{X: x, Y: y}.Name())
	}
	return p.ID
}

// ---------------------------------------------------------------------------
// Per-piece movement
// ---------------------------------------------------------------------------

func TestPieceMovementRules(t *testing.T) {
	tests := []struct {
		name   string
		setup  []spec
		mover  spec // the piece under test (must appear in setup)
		to     Cell
		legal  bool
		reason string
	}{
		{
			name:  "chariot slides down an open file",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}, {SideRed, KindChariot, 0, 9}},
			mover: spec{SideRed, KindChariot, 0, 9}, to: Cell{X: 0, Y: 3}, legal: true,
		},
		{
			name: "chariot cannot jump a blocker",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0},
				{SideRed, KindChariot, 0, 9}, {SideBlack, KindSoldier, 0, 5}},
			mover: spec{SideRed, KindChariot, 0, 9}, to: Cell{X: 0, Y: 3}, legal: false,
			reason: "blocked by the soldier on A6",
		},
		{
			name:  "horse moves in an L",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}, {SideRed, KindHorse, 4, 5}},
			mover: spec{SideRed, KindHorse, 4, 5}, to: Cell{X: 5, Y: 3}, legal: true,
		},
		{
			name: "horse is stopped by a blocked leg",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0},
				{SideRed, KindHorse, 4, 5}, {SideRed, KindSoldier, 4, 4}},
			mover: spec{SideRed, KindHorse, 4, 5}, to: Cell{X: 5, Y: 3}, legal: false,
			reason: "chân mã blocked at E5",
		},
		{
			name:  "elephant moves two points diagonally",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}, {SideRed, KindElephant, 2, 9}},
			mover: spec{SideRed, KindElephant, 2, 9}, to: Cell{X: 4, Y: 7}, legal: true,
		},
		{
			name:  "elephant may not cross the river",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}, {SideRed, KindElephant, 2, 5}},
			mover: spec{SideRed, KindElephant, 2, 5}, to: Cell{X: 4, Y: 3}, legal: false,
			reason: "red elephant cannot reach rank 4",
		},
		{
			name: "elephant is stopped by a blocked eye",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0},
				{SideRed, KindElephant, 2, 9}, {SideBlack, KindSoldier, 3, 8}},
			mover: spec{SideRed, KindElephant, 2, 9}, to: Cell{X: 4, Y: 7}, legal: false,
			reason: "mắt tượng blocked at D9",
		},
		{
			name:  "advisor moves diagonally inside the palace",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}, {SideRed, KindAdvisor, 3, 9}},
			mover: spec{SideRed, KindAdvisor, 3, 9}, to: Cell{X: 4, Y: 8}, legal: true,
		},
		{
			name:  "advisor may not leave the palace",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}, {SideRed, KindAdvisor, 3, 7}},
			mover: spec{SideRed, KindAdvisor, 3, 7}, to: Cell{X: 2, Y: 6}, legal: false,
			reason: "C7 is outside the palace",
		},
		{
			name:  "general steps orthogonally inside the palace",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}},
			mover: spec{SideRed, KindGeneral, 4, 9}, to: Cell{X: 4, Y: 8}, legal: true,
		},
		{
			name:  "general may not leave the palace",
			setup: []spec{{SideRed, KindGeneral, 3, 9}, {SideBlack, KindGeneral, 5, 0}},
			mover: spec{SideRed, KindGeneral, 3, 9}, to: Cell{X: 2, Y: 9}, legal: false,
			reason: "C10 is outside the palace",
		},
		{
			name:  "cannon moves like a chariot when not capturing",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}, {SideRed, KindCannon, 1, 7}},
			mover: spec{SideRed, KindCannon, 1, 7}, to: Cell{X: 1, Y: 4}, legal: true,
		},
		{
			name: "cannon captures over exactly one screen",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0},
				{SideRed, KindCannon, 1, 7}, {SideRed, KindSoldier, 1, 5}, {SideBlack, KindChariot, 1, 2}},
			mover: spec{SideRed, KindCannon, 1, 7}, to: Cell{X: 1, Y: 2}, legal: true,
		},
		{
			name: "cannon cannot capture over two screens",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0},
				{SideRed, KindCannon, 1, 7}, {SideRed, KindSoldier, 1, 5}, {SideRed, KindSoldier, 1, 4},
				{SideBlack, KindChariot, 1, 2}},
			mover: spec{SideRed, KindCannon, 1, 7}, to: Cell{X: 1, Y: 2}, legal: false,
			reason: "two screens between cannon and target",
		},
		{
			name: "cannon cannot move onto an empty square past a screen",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0},
				{SideRed, KindCannon, 1, 7}, {SideRed, KindSoldier, 1, 5}},
			mover: spec{SideRed, KindCannon, 1, 7}, to: Cell{X: 1, Y: 3}, legal: false,
			reason: "quiet moves may not hop",
		},
		{
			name:  "soldier advances one point before the river",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}, {SideRed, KindSoldier, 4, 6}},
			mover: spec{SideRed, KindSoldier, 4, 6}, to: Cell{X: 4, Y: 5}, legal: true,
		},
		{
			name:  "soldier may not move sideways before the river",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}, {SideRed, KindSoldier, 4, 6}},
			mover: spec{SideRed, KindSoldier, 4, 6}, to: Cell{X: 3, Y: 6}, legal: false,
			reason: "not yet across the river",
		},
		{
			name:  "soldier may move sideways after the river",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}, {SideRed, KindSoldier, 4, 4}},
			mover: spec{SideRed, KindSoldier, 4, 4}, to: Cell{X: 3, Y: 4}, legal: true,
		},
		{
			name:  "soldier may never retreat",
			setup: []spec{{SideRed, KindGeneral, 4, 9}, {SideBlack, KindGeneral, 5, 0}, {SideRed, KindSoldier, 4, 4}},
			mover: spec{SideRed, KindSoldier, 4, 4}, to: Cell{X: 4, Y: 5}, legal: false,
			reason: "backwards is never allowed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := build(t, ActorPlayer, tc.setup...)
			pieceID := at(t, g, tc.mover.x, tc.mover.y)

			_, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, PieceID: pieceID, To: tc.to})
			if tc.legal && err != nil {
				t.Fatalf("expected %s→%s to be legal, got: %v",
					Cell{X: tc.mover.x, Y: tc.mover.y}.Name(), tc.to.Name(), err)
			}
			if !tc.legal {
				if err == nil {
					t.Fatalf("expected %s→%s to be rejected (%s), but it was accepted",
						Cell{X: tc.mover.x, Y: tc.mover.y}.Name(), tc.to.Name(), tc.reason)
				}
				if !errors.Is(err, ErrIllegalMove) {
					t.Fatalf("expected ErrIllegalMove, got %v", err)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Turn and ownership — the defect that let a player move the opponent's pieces
// ---------------------------------------------------------------------------

func TestRejectsMovingOpponentPiece(t *testing.T) {
	g := NewGame("ownership")
	blackSoldier := at(t, g, 4, 3)

	_, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, PieceID: blackSoldier, To: Cell{X: 4, Y: 4}})
	if !errors.Is(err, ErrNotYourPiece) {
		t.Fatalf("player moving a black piece: got %v, want ErrNotYourPiece", err)
	}
	if len(g.Moves) != 0 {
		t.Fatalf("rejected move was still recorded: %d moves", len(g.Moves))
	}
}

func TestRejectsMovingOutOfTurn(t *testing.T) {
	g := NewGame("turns")
	if _, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, From: Cell{X: 4, Y: 6}, To: Cell{X: 4, Y: 5}}); err != nil {
		t.Fatalf("opening move rejected: %v", err)
	}
	if g.Turn != ActorAI {
		t.Fatalf("turn did not pass to ai, got %q", g.Turn)
	}

	_, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, From: Cell{X: 0, Y: 6}, To: Cell{X: 0, Y: 5}})
	if !errors.Is(err, ErrNotYourTurn) {
		t.Fatalf("player moving twice: got %v, want ErrNotYourTurn", err)
	}
	if len(g.Moves) != 1 {
		t.Fatalf("out-of-turn move was recorded: %d moves", len(g.Moves))
	}
}

func TestEmptyActorDefaultsToSideOnTurn(t *testing.T) {
	// This is what the hardware endpoint relies on: the board reports a move
	// without knowing which seat is which.
	g := NewGame("hardware")
	move, err := ApplyMove(g, MoveRequest{From: Cell{X: 4, Y: 6}, To: Cell{X: 4, Y: 5}})
	if err != nil {
		t.Fatalf("inferred-actor move rejected: %v", err)
	}
	if move.Actor != ActorPlayer || move.Side != SideRed {
		t.Fatalf("got actor=%q side=%q, want player/red", move.Actor, move.Side)
	}
}

// ---------------------------------------------------------------------------
// Check, mate and the flying general
// ---------------------------------------------------------------------------

func TestFlyingGeneralIsIllegal(t *testing.T) {
	// Red general on E1, black general on E10, nothing between: red's advisor
	// stepping off the file would be fine, but moving the general onto the file
	// must be refused.
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 3, 9},
		spec{SideBlack, KindGeneral, 4, 0},
	)
	_, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, From: Cell{X: 3, Y: 9}, To: Cell{X: 4, Y: 9}})
	if !errors.Is(err, ErrIllegalMove) {
		t.Fatalf("generals facing each other: got %v, want ErrIllegalMove", err)
	}
}

func TestCannotLeaveOwnGeneralInCheck(t *testing.T) {
	// The red advisor on E2 is the only thing shielding the general from the
	// black chariot on E5; moving it aside is illegal.
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideRed, KindAdvisor, 4, 8},
		spec{SideBlack, KindGeneral, 3, 0},
		spec{SideBlack, KindChariot, 4, 5},
	)
	_, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, From: Cell{X: 4, Y: 8}, To: Cell{X: 3, Y: 7}})
	if !errors.Is(err, ErrIllegalMove) {
		t.Fatalf("pinned advisor move: got %v, want ErrIllegalMove", err)
	}
}

func TestDetectsCheck(t *testing.T) {
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideRed, KindChariot, 0, 5},
		spec{SideBlack, KindGeneral, 4, 0},
	)
	// Chariot swings onto the black general's file, giving check.
	if _, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, From: Cell{X: 0, Y: 5}, To: Cell{X: 4, Y: 5}}); err != nil {
		t.Fatalf("checking move rejected: %v", err)
	}
	if g.Status != StatusCheck {
		t.Fatalf("status = %q, want %q", g.Status, StatusCheck)
	}
	if !g.InCheck(SideBlack) {
		t.Fatal("black should be in check")
	}
}

func TestDetectsCheckmate(t *testing.T) {
	// Back-rank mate. Black's general sits on E10 with its own soldier on E5
	// screening the red general, so black is not yet in check. Red swings a
	// chariot to A10: the general is attacked along rank 10, D10 and F10 are
	// covered by that same chariot once the general steps aside, and E9 is
	// covered by the chariot on I9. Nothing can interpose.
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideRed, KindChariot, 0, 5},
		spec{SideRed, KindChariot, 8, 1},
		spec{SideBlack, KindGeneral, 4, 0},
		spec{SideBlack, KindSoldier, 4, 5},
	)
	if g.InCheck(SideBlack) {
		t.Fatal("fixture is wrong: black must not already be in check")
	}
	if _, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, From: Cell{X: 0, Y: 5}, To: Cell{X: 0, Y: 0}}); err != nil {
		t.Fatalf("mating move rejected: %v", err)
	}
	if g.Status != StatusCheckmate {
		t.Fatalf("status = %q (winner %q), want checkmate", g.Status, g.Winner)
	}
	if g.Winner != ActorPlayer {
		t.Fatalf("winner = %q, want player", g.Winner)
	}
	if g.HasLegalMove(SideBlack) {
		t.Fatal("black still has a legal move, so this is not mate")
	}
}

func TestMovesAfterGameOverAreRejected(t *testing.T) {
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideBlack, KindGeneral, 4, 0},
	)
	g.Status = StatusCheckmate
	_, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, From: Cell{X: 4, Y: 9}, To: Cell{X: 4, Y: 8}})
	if !errors.Is(err, ErrGameOver) {
		t.Fatalf("got %v, want ErrGameOver", err)
	}
}

// ---------------------------------------------------------------------------
// Draw rules
// ---------------------------------------------------------------------------

func TestThreefoldRepetitionIsADraw(t *testing.T) {
	// Two lone chariots shuffling between two squares reproduces the same
	// position every four plies.
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideRed, KindChariot, 0, 9},
		spec{SideBlack, KindGeneral, 3, 0},
		spec{SideBlack, KindChariot, 8, 0},
	)

	cycle := []MoveRequest{
		{Actor: ActorPlayer, From: Cell{X: 0, Y: 9}, To: Cell{X: 0, Y: 8}},
		{Actor: ActorAI, From: Cell{X: 8, Y: 0}, To: Cell{X: 8, Y: 1}},
		{Actor: ActorPlayer, From: Cell{X: 0, Y: 8}, To: Cell{X: 0, Y: 9}},
		{Actor: ActorAI, From: Cell{X: 8, Y: 1}, To: Cell{X: 8, Y: 0}},
	}

	for round := 0; round < 6 && g.Status != StatusDraw; round++ {
		for _, req := range cycle {
			if g.Status == StatusDraw {
				break
			}
			if _, err := ApplyMove(g, req); err != nil {
				t.Fatalf("round %d: shuffle move rejected: %v", round, err)
			}
		}
	}

	if g.Status != StatusDraw {
		t.Fatalf("status = %q after repeated shuffling, want draw", g.Status)
	}
	if g.DrawReason != DrawRepetition {
		t.Fatalf("draw_reason = %q, want %q", g.DrawReason, DrawRepetition)
	}
	if g.Winner != "" {
		t.Fatalf("a draw must have no winner, got %q", g.Winner)
	}
}

func TestMoveLimitIsADraw(t *testing.T) {
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideBlack, KindGeneral, 5, 0},
	)
	// Start one ply short of the limit so a single quiet move trips it. The
	// repetition counter is disabled here to isolate the move-limit rule.
	g.plySinceCapture = MoveLimitPlies - 1
	g.repetitions = map[uint64]int{}

	if _, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, From: Cell{X: 4, Y: 9}, To: Cell{X: 4, Y: 8}}); err != nil {
		t.Fatalf("quiet move rejected: %v", err)
	}
	if g.Status != StatusDraw || g.DrawReason != DrawMoveLimit {
		t.Fatalf("status=%q reason=%q, want draw/%s", g.Status, g.DrawReason, DrawMoveLimit)
	}
}

func TestCaptureResetsTheMoveLimit(t *testing.T) {
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideRed, KindChariot, 0, 9},
		spec{SideBlack, KindGeneral, 3, 0},
		spec{SideBlack, KindSoldier, 0, 4},
	)
	g.plySinceCapture = MoveLimitPlies - 1

	if _, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, From: Cell{X: 0, Y: 9}, To: Cell{X: 0, Y: 4}}); err != nil {
		t.Fatalf("capture rejected: %v", err)
	}
	if g.Status == StatusDraw {
		t.Fatal("a capture must reset the move-limit counter")
	}
	if g.plySinceCapture != 0 {
		t.Fatalf("plySinceCapture = %d after a capture, want 0", g.plySinceCapture)
	}
}

// ---------------------------------------------------------------------------
// Bookkeeping
// ---------------------------------------------------------------------------

func TestCaptureMarksPieceDeadAndFreesTheSquare(t *testing.T) {
	g := build(t, ActorPlayer,
		spec{SideRed, KindGeneral, 4, 9},
		spec{SideRed, KindChariot, 0, 9},
		spec{SideBlack, KindGeneral, 3, 0},
		spec{SideBlack, KindSoldier, 0, 4},
	)
	victim := at(t, g, 0, 4)

	move, err := ApplyMove(g, MoveRequest{Actor: ActorPlayer, From: Cell{X: 0, Y: 9}, To: Cell{X: 0, Y: 4}})
	if err != nil {
		t.Fatalf("capture rejected: %v", err)
	}
	if move.Captured != victim {
		t.Fatalf("captured = %q, want %q", move.Captured, victim)
	}
	if idx := g.FindPiece(victim); idx >= 0 {
		t.Fatal("captured piece is still listed as alive")
	}
	if p := g.PieceAt(0, 4); p == nil || p.Kind != KindChariot {
		t.Fatalf("chariot did not land on A5, found %+v", p)
	}
}

func TestCloneIsIndependent(t *testing.T) {
	g := NewGame("clone")
	c := g.Clone()

	if _, err := ApplyMove(c, MoveRequest{From: Cell{X: 4, Y: 6}, To: Cell{X: 4, Y: 5}}); err != nil {
		t.Fatalf("move on clone rejected: %v", err)
	}
	if len(g.Moves) != 0 {
		t.Fatalf("original mutated through the clone: %d moves", len(g.Moves))
	}
	if p := g.PieceAt(4, 6); p == nil {
		t.Fatal("original lost the soldier on E4")
	}
}

func TestLegalMovesMatchesOpeningCount(t *testing.T) {
	g := NewGame("legal")
	// Each chariot in the opening array has exactly two legal moves: one step
	// forward along its file, and one along the back rank.
	if got := len(g.LegalMoves("r-r1")); got != 2 {
		t.Fatalf("red chariot has %d legal moves, want 2", got)
	}
	if got := len(g.LegalMoves("unknown-piece")); got != 0 {
		t.Fatalf("unknown piece returned %d moves, want 0", got)
	}
}

func TestResignHandsTheWinToTheOtherSeat(t *testing.T) {
	g := NewGame("resign")
	if err := g.Resign(ActorPlayer); err != nil {
		t.Fatalf("resign failed: %v", err)
	}
	if g.Winner != ActorAI || !g.Over() {
		t.Fatalf("winner=%q status=%q, want ai/over", g.Winner, g.Status)
	}
	if err := g.Resign(ActorAI); !errors.Is(err, ErrGameOver) {
		t.Fatalf("double resign: got %v, want ErrGameOver", err)
	}
}
