// Package xiangqi implements the Xiangqi (Chinese chess / cờ tướng) domain
// model: the board, the full rule set, game-state transitions and the search
// engine that drives the AI opponent.
//
// The package is deliberately free of I/O, HTTP and concurrency concerns so it
// can be unit-tested in isolation and reused by the hardware bridge.
package xiangqi

import "time"

// Board dimensions. Files (x) run 0..8 left-to-right, ranks (y) run 0..9 from
// the black home rank (y=0) down to the red home rank (y=9).
const (
	BoardWidth  = 9
	BoardHeight = 10
)

// Piece colours.
const (
	SideRed   = "red"
	SideBlack = "black"
)

// Actors. An actor is a *seat* at the table; a side is a *colour*. The mapping
// between them lives on Game (PlayerSide / AISide) so the physical board can be
// set up with either colour facing the human.
const (
	ActorPlayer = "player"
	ActorAI     = "ai"
)

// Piece kinds.
const (
	KindGeneral  = "general"
	KindAdvisor  = "advisor"
	KindElephant = "elephant"
	KindHorse    = "horse"
	KindChariot  = "chariot"
	KindCannon   = "cannon"
	KindSoldier  = "soldier"
)

// Game statuses. These are part of the public JSON contract consumed by the
// web viewer and the board firmware.
const (
	StatusWaiting   = "waiting"
	StatusPlaying   = "playing"
	StatusCheck     = "check"
	StatusCheckmate = "checkmate"
	StatusStalemate = "stalemate"
	StatusDraw      = "draw"
)

// Draw reasons reported alongside StatusDraw.
const (
	DrawRepetition = "repetition"
	DrawMoveLimit  = "move_limit"
)

// MoveLimitPlies is the number of consecutive plies without a capture after
// which the game is declared drawn (the "60-move rule": 60 moves per side).
const MoveLimitPlies = 120

// Cell is a board coordinate.
type Cell struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// InBounds reports whether the cell lies on the board.
func (c Cell) InBounds() bool {
	return c.X >= 0 && c.X < BoardWidth && c.Y >= 0 && c.Y < BoardHeight
}

// fileNames and rankNames back Cell.Name. Lookup tables rather than rune
// arithmetic: the board is a fixed size, so this is both faster and free of the
// integer-conversion questions arithmetic on coordinates would raise.
var (
	fileNames = [BoardWidth]string{"A", "B", "C", "D", "E", "F", "G", "H", "I"}
	rankNames = [BoardHeight]string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}
)

// Name renders the cell in the A1..I10 notation used by the UI and logs.
func (c Cell) Name() string {
	if !c.InBounds() {
		return "??"
	}
	return fileNames[c.X] + rankNames[c.Y]
}

// Piece is a single man on the board. Captured pieces stay in the slice with
// Alive=false so the viewer can render the captured tray and so piece IDs
// remain stable for the whole game.
type Piece struct {
	ID    string `json:"id"`
	Side  string `json:"side"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Alive bool   `json:"alive"`
}

// Cell returns the piece's current position.
func (p Piece) Cell() Cell { return Cell{X: p.X, Y: p.Y} }

// Move is a completed, validated move recorded in the game history.
type Move struct {
	ID        int       `json:"id"`
	Actor     string    `json:"actor"`
	Side      string    `json:"side"`
	PieceID   string    `json:"piece_id"`
	From      Cell      `json:"from"`
	To        Cell      `json:"to"`
	Captured  string    `json:"captured,omitempty"`
	Path      []Cell    `json:"path"`
	StartedAt time.Time `json:"started_at"`
	EndedAt   time.Time `json:"ended_at"`
	Note      string    `json:"note"`
}

// MoveRequest is an inbound move from the web UI, the AI or the physical board.
//
// Actor may be empty, in which case it defaults to whoever is on turn — this is
// what lets the board firmware post moves without knowing about seats. From may
// be omitted when PieceID is supplied and vice versa.
type MoveRequest struct {
	Actor   string `json:"actor"`
	From    Cell   `json:"from"`
	To      Cell   `json:"to"`
	Note    string `json:"note"`
	PieceID string `json:"piece_id"`
}

// Game is the full state of one match. It is a value object: the store owns
// synchronisation, this package only ever mutates a Game the caller exclusively
// holds.
type Game struct {
	ID         string    `json:"id"`
	Status     string    `json:"status"`
	Turn       string    `json:"turn"`
	PlayerSide string    `json:"player_side"`
	AISide     string    `json:"ai_side"`
	Winner     string    `json:"winner,omitempty"`
	DrawReason string    `json:"draw_reason,omitempty"`
	AutoAI     bool      `json:"auto_ai"`
	Difficulty int       `json:"difficulty"`
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
	Pieces     []Piece   `json:"pieces"`
	Moves      []Move    `json:"moves"`
	LastMove   *Move     `json:"last_move,omitempty"`

	// grid is an occupancy index: grid[y][x] holds 1+index into Pieces, or 0
	// when the square is empty. It removes the linear scan from the hot path of
	// the search engine and is rebuilt by Rebuild after any external mutation
	// (including JSON decoding).
	grid [BoardHeight][BoardWidth]int

	// plySinceCapture backs the move-limit draw rule.
	plySinceCapture int
	// repetitions counts how often each position hash has been reached.
	repetitions map[uint64]int
}

// Opponent returns the other colour.
func Opponent(side string) string {
	if side == SideRed {
		return SideBlack
	}
	return SideRed
}

// NextActor returns the actor that moves after the given one.
func NextActor(actor string) string {
	if actor == ActorAI {
		return ActorPlayer
	}
	return ActorAI
}

// SideForActor maps a seat to the colour it plays.
func (g *Game) SideForActor(actor string) string {
	if actor == ActorPlayer {
		return g.PlayerSide
	}
	return g.AISide
}

// ActorForSide maps a colour back to the seat that plays it.
func (g *Game) ActorForSide(side string) string {
	if side == g.PlayerSide {
		return ActorPlayer
	}
	return ActorAI
}

// TurnSide is the colour to move.
func (g *Game) TurnSide() string { return g.SideForActor(g.Turn) }

// Over reports whether the game has finished and no further moves are legal.
func (g *Game) Over() bool {
	switch g.Status {
	case StatusCheckmate, StatusStalemate, StatusDraw:
		return true
	}
	return false
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
