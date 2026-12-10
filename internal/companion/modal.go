package companion

// Modal is the Modal CLI: `lattice setup` runs `modal setup` through it to
// sign in to Modal. Campaigns themselves talk to Modal through
// its Go SDK, so without the CLI only that sign-in is off.
var Modal = Register(Spec{
	Name:    "modal",
	Feature: "Modal sign-in from lattice setup",
	Hint:    "pip install modal",
})
