// Package task provides task.Context, a goroutine lifecycle wrapper modeled on
// a conventional parent-child process tree: close propagation, idle-close, and
// integrated logging.
package task

import (
	"context"
	"time"

	"github.com/art-media-platform/amp.SDK/stdlib/alog"
	"github.com/art-media-platform/amp.SDK/stdlib/tag"
)

// Start starts a new Context with no parent Context.
func Start(task Task) (Context, error) {
	return Context((*ctx)(nil)).StartChild(task)
}

// Go starts fn as a new child Context of parent that runs to completion and
// then idle-closes — the Context equivalent of launching a goroutine. fn runs
// in its own goroutine; the child idle-closes once fn returns. For a long-lived
// worker, fn blocks on ctx.Closing() and returns on shutdown.
//
// A nil parent makes it a root, as with Start. Returns ErrNotRunning if parent
// is no longer running. Equivalent to:
//
//	parent.StartChild(Task{
//	    Info:  Info{Label: label, IdleClose: time.Nanosecond},
//	    OnRun: fn,
//	})
func Go(parent Context, label string, fn func(ctx Context)) (Context, error) {
	if parent == nil {
		parent = Context((*ctx)(nil))
	}
	return parent.StartChild(Task{
		Info: Info{
			Label:     label,
			IdleClose: time.Nanosecond,
		},
		OnRun: fn,
	})
}

// NewChild starts a supervision-only Context as a child of parent: it has no
// work body and no idle-close, so it stays Running until Close() is called on
// it (or until parent closes, which propagates Close down to it). Use it for a
// named join/grouping node whose lifetime a caller manages explicitly — e.g. a
// per-connection container whose children are the real workers, or a marker
// that stays open for the duration of an external transfer. Unlike Go (which
// enables IdleClose and runs fn in its own goroutine), NewChild spawns no
// goroutine of its own beyond the lifecycle monitor and never idle-closes; its
// Done() fires only after Close() and after every child it adopted has drained.
//
// A nil parent makes it a root, as with Start. Returns ErrNotRunning if parent
// is no longer running.  Equivalent to parent.StartChild(Task{Info: Info{Label:
// label}}).
func NewChild(parent Context, label string) (Context, error) {
	if parent == nil {
		parent = Context((*ctx)(nil))
	}
	return parent.StartChild(Task{Info: Info{Label: label}})
}

// ClosingContext adapts ctx to a context.Context whose Done() is ctx.Closing().
// A task.Context's own Done() fires only after its work body has returned, so
// a body that hands its Context to a wait (a TxCommit.Context, a loader's
// select) would wait on itself; a Detach body that feeds a
// context.Context-taking wait passes this adapter instead (ZO §1.2).  Err()
// reports context.Canceled once closing has begun, as the Context's own does.
func ClosingContext(ctx Context) context.Context {
	return closingContext{ctx}
}

type closingContext struct {
	Context
}

func (adapter closingContext) Done() <-chan struct{} { return adapter.Context.Closing() }

// Detach starts fn as a child of parent that is registered in the tree but
// does not hold parent's drain reservation. Like Go, fn runs in its own
// goroutine and the child idle-closes when fn returns; like every child, it is
// visible to PrintContextTree (marked "[detached]") and its Closing() fires
// with parent's. Unlike Go, parent's Done() does not wait for it and it does
// not keep an idle-closing parent alive. If parent finalizes while the child
// is still live (fn has not returned, or it has children outstanding), parent
// logs one warning naming it and counts it — see Context.AbandonedChildren.
//
// The one legal use is work that may park in the substrate — a source read
// with no deadline, a write toward a peer that stopped draining — and must not
// wedge its owner's shutdown (AOM ZO-design-conventions.md §1.2). Owned work
// uses Go; the parent drains it. State the reason at the call site. fn should
// still leave on ctx.Closing() wherever it can — Detach bounds the damage of
// the one path that cannot, it does not excuse the others. The permission is
// transitive: a detached child can outlive the root, so every resource fn can
// reach must fail closed after its close — a typed error, never a nil handle.
//
// A nil parent makes it a root, as with Start. Returns ErrNotRunning if parent
// is no longer running.
func Detach(parent Context, label string, fn func(ctx Context)) (Context, error) {
	if parent == nil {
		parent = Context((*ctx)(nil))
	}
	return parent.StartChild(Task{
		Info: Info{
			Label:     label,
			IdleClose: time.Nanosecond,
			detached:  true,
		},
		OnRun: fn,
	})
}

// Info is the descriptor a Context is started with: its identity, its log
// label, and optional caller-supplied metadata. It is set once at StartChild
// and exposed read-only via Context.Info(); the framework reads Label (logging)
// and IdleClose (idle-close), the rest is for the caller.
type Info struct {
	TaskID     tag.UID // universally unique instance ID — assigned automatically when unset
	Label      string  // logging and debugging label — empty inherits the parent's label at StartChild
	Attachment any     // optional user-defined value
	DebugMode  bool    // when set, a context logs more verbosely and can perform (or log) expensive diagnostics

	// If > 0, Context.CloseWhenIdle() is automatically called when the last
	// remaining child is closed or when OnRun() completes, whichever occurs later.
	//
	// This does not take effect unless OnRun is given or a child is started.
	IdleClose time.Duration

	// IdleExempt: the child lives with its parent — closed with it and drained
	// before the parent finalizes, like any owned child — but does not count
	// toward the parent's idle-close.  For a relay or watcher whose presence
	// must never keep an idle parent alive (a Detach child holds neither the
	// drain nor the idle count; an IdleExempt child holds the drain only).
	IdleExempt bool

	detached bool // set only by Detach: registered under the parent without holding its drain reservation
}

// Task is a parameter block used to start a new Context and contains hooks for
// each stage of the Context's lifecycle.
//
// An owned child's OnStart, OnRun and hooks all run inside its parent's
// drain: the parent's OnClosed and Done() follow them, as do those of each
// further ancestor up to and including the nearest Detach one.  A hook or
// body that waits on such an ancestor's Done() never returns (ZO §1.2).
type Task struct {
	Info

	OnStart        func(ctx Context) error // Blocking fn called in StartChild(). If it errors, the child is closed, StartChild() returns the err, and OnRun is never called.
	OnRun          func(ctx Context)       // Async work body run in its own goroutine. When it returns, idle-close is enabled if Info.IdleClose > 0.
	OnClosing      func()                  // Called immediately after Close() is first called, while self & children are closing.
	OnChildClosing func(child Context)     // Called immediately after the child's OnClosing() is called.
	OnClosed       func()                  // Called after Close() and all children have completed Close() (but immediately before Done() is released).
}

// Context is an expanded context.Context, featuring:
//   - integrated logging, removing guesswork of which Context logged what
//   - "child" Contexts such that Close() will cause a Context's children to close
//   - automatic idle-close of Contexts after a period of inactivity
//   - the OnClosing() hook, allowing cleanup to occur when a Context is closed but before its parent is closed.
//   - PrintTreePeriodically() which visualizes a Context's child tree and is helpful for debugging in large projects.
type Context interface {

	// Log returns this Context's logger, labeled with Info.Label.
	Log() alog.Logger

	// Includes functionality and behavior of a context.Context, with these
	// refinements: Err() returns context.Canceled as soon as Close() is called
	// (i.e. once Closing() fires), ahead of Done(); Value() always returns nil;
	// and there is no Deadline.
	context.Context

	// Returns a snapshot of this Context's Info.
	Info() Info

	// Creates a new child Context for the given Task — the sole spawn primitive.
	// If OnStart() returns an error, then child.Close() is immediately called and
	// the error is returned.  The package-level Start, Go, and NewChild wrap this
	// for the common cases.
	StartChild(task Task) (Context, error)

	// Atomically appends all child Contexts to the given slice and returns the new
	// slice.  The total blocking time is minimal as only a slice is populated.
	GetChildren(in []Context) []Context

	// Atomically iterates over all child Contexts and calls the given function.
	// The total blocking time is proportional to the number of children and
	// running time of the given function.
	ForEachChild(fn func(child Context))

	// Initiates task shutdown and causes all children's Close() to be called —
	// non-blocking.  Close can be called multiple times but calls after the first
	// are in effect ignored.  Closing() fires and OnClosing() runs, while children
	// are closed concurrently in breadth-first order.  Once all children and
	// OnRun() have drained, OnClosed() runs and then Done() fires.
	Close() error

	// Schedules Close() to run once this Context has been idle for the given
	// delay.  A Context is idle when OnRun() has completed and it has no children.
	// Subsequent calls update the delay, restarting the countdown; a delay <= 0
	// disables the pending idle-close.  A later PreventIdleClose() floor takes
	// precedence over the delay.
	CloseWhenIdle(delay time.Duration)

	// Ensures that this Context will not automatically idle-close until the given
	// delay has passed.  If previous PreventIdleClose calls were made, the more
	// limiting (later) delay is retained. Each call restarts any pending idle countdown.
	//
	// Returns false if this Context has already begun closing.
	PreventIdleClose(delay time.Duration) bool

	// Signals when Close() has been called — ahead of Done().  OnClosing() then
	// runs and children close concurrently; once they (and OnRun) drain,
	// OnClosed() runs before Done() fires.
	Closing() <-chan struct{}

	// Signals when Close() has fully executed, every owned child's Done() has
	// fired, and OnClosed() has completed.  A Detach child still live is not
	// waited for.
	Done() <-chan struct{}

	// Reports how many Detach children were still live when this Context
	// finalized: 0 until Done() fires, and 0 afterward when none was abandoned.
	AbandonedChildren() int
}
