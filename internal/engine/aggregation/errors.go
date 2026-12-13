package aggregation

import "errors"

var (
	ErrNegativeArgument    = errors.New("aggregation: $limit/$skip argument must not be negative")
	ErrInvalidStage        = errors.New("aggregation: invalid pipeline stage")
	ErrUnknownStage        = errors.New("aggregation: unknown pipeline stage")
	ErrUnknownAccumulator  = errors.New("aggregation: unknown accumulator")
	ErrMemoryLimitExceeded = errors.New("aggregation: pipeline stage exceeded its memory budget")
)
