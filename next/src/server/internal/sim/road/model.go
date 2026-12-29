// Package road runs Lion Road at 20 Hz. No clocks, sockets or global RNG.
// Positions are integer world units, independent of client resolution.
package road

const (
	Aim    = 40
	Lock   = 20
	Dash   = 8
	Full   = 24
	BossHP = 240
)

type Point struct{ X, Y int }
type Config struct {
	Quick bool
	Kit   int
}
type Input struct {
	ID, DX, DY                    int
	Held, Interact, Special, Tech bool
}
type Actor struct {
	Insert                                    byte
	Grade                                     int
	Ember                                     bool
	drawUntil, drawBeforeStep                 int
	TechCD, Cover                             int
	CoverUsed                                 bool
	RescueKnife                               bool
	Relic                                     byte
	Stride                                    int
	Credit                                    Credit
	Tether                                    int
	Tool                                      byte
	Kit                                       Kit
	Guard, Cooldown, Power                    int
	ID                                        int
	At                                        Point
	HP, Charge, Recovery, Work, Shots, Dodges int
	Quick, Hit                                bool
}
type Obstacle struct {
	ID         int
	Kind       string
	At         Point
	Radius, HP int
}
type Event struct {
	Kind      string
	ID, Value int
}
type State struct {
	Vault                          Vault
	ChillUntil                     int
	EchoGuard                      bool
	Waiting                        int // Expected party size while assembling, zero in combat.
	Well                           WellState
	Tick, Left, Bull, Cart, Breaks int
	Phase                          string
	Players                        []Actor
	Objects                        []Obstacle
	Origin, Beast, End             Point
	Target                         int
	Done                           bool
}

func New(cfg Config) State {
	kit, ok := StartKit(cfg.Kit)
	if !ok {
		id := 1
		if cfg.Quick {
			id = 2
		}
		kit, _ = StartKit(id)
	}
	return State{Left: Aim, Bull: BossHP, Cart: 2, Phase: "aim", Players: []Actor{{ID: 1, HP: 3, Quick: kit.ID == 2, Kit: kit}}, Objects: []Obstacle{
		{ID: 1, Kind: "gate", HP: 1}, {ID: 2, Kind: "cart", HP: 2}, {ID: 3, Kind: "gate", HP: 1},
	}}
}
