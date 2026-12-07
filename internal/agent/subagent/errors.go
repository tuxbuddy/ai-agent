package subagent

import "errors"

// Common errors for the subagent package.
var (
	ErrEmptyName         = errors.New("sub-agent name cannot be empty")
	ErrNilDefinition     = errors.New("sub-agent definition cannot be nil")
	ErrNilExecutor       = errors.New("executor cannot be nil")
	ErrNoRegistry        = errors.New("either ParentRegistry or CustomRegistry must be provided")
	ErrAlreadyRunning    = errors.New("sub-agent is already running")
	ErrAlreadyRegistered = errors.New("sub-agent already registered")
	ErrEmptyOutput       = errors.New("empty output not allowed")
	ErrValidationFailed  = errors.New("validation failed")
)
