package query

import "errors"

var (
	errNegativeLimit = errors.New("query: limit must not be negative")
	errNegativeSkip  = errors.New("query: skip must not be negative")
	// ErrMemoryLimitExceeded is returned by SortOp when buffering input
	// for an in-memory sort would exceed its configured byte budget.
	// See docs/QUERY_ENGINE_DESIGN.md §13: spilling to disk is the
	// long-term plan; this implementation enforces the budget by
	// failing clearly instead, which is the documented Milestone 5
	// scope (see IMPLEMENTATION_CHECKLIST.md).
	ErrMemoryLimitExceeded = errors.New("query: sort exceeded its memory budget")
)
