package runner

import (
	"errors"
	"time"
)

// Budget is the limits of one Semantic Run. However the Semantic Agents judge,
// a run never goes beyond them.
type Budget struct {
	// Layers caps how many layers a run takes.
	Layers int
	// Rounds caps how many rounds the agents of the space take, all layers
	// together.
	Rounds int
	// Duration caps how long a run takes.
	Duration time.Duration
	// Stall is how many layers in a row may make no progress, no change that
	// has not been made before, before the run is forced to stop.
	Stall int
	// Tokens caps how many tokens the agents of the space process, all
	// layers together; 0 sets no limit, as for agents whose harnesses do not
	// tell their usage.
	Tokens int64
}

func (b Budget) validate() error {
	switch {
	case b.Layers <= 0 || b.Rounds <= 0 || b.Duration <= 0 || b.Stall <= 0:
		return errors.New("runner: the limits of layers, rounds, time and stalling must be positive")
	case b.Tokens < 0:
		return errors.New("runner: a negative limit of tokens")
	}
	return nil
}

func (b Budget) limits() Limits { return Limits{Rounds: b.Rounds, Tokens: b.Tokens} }
