// Package runner is Knowledge Runner: it runs semantic organization over the
// knowledge Knowledge Runtime holds. It starts a Semantic Run, hands its
// input to the space of Semantic Agents, and each time the space goes quiet
// decides from what actually took effect whether to go on with the objects it
// affected or how the run ends: completed, waiting for what it cannot do now,
// or forced to stop by a limit or a lack of progress.
//
// It makes no semantic judgment and calls no model: the Semantic Agents judge,
// Knowledge Runtime keeps the state, and the runner only controls. It depends
// on neither: what it needs of them is the interfaces it declares, which
// Knowledge Runtime and the agents' side implement.
package runner
