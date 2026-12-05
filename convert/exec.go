package convert

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// ErrToolMissing means an external program needed for the conversion is not
// installed or not on PATH.
var ErrToolMissing = errors.New("required tool not found on PATH")

// ToolError is returned when an external tool exits unsuccessfully. Stderr
// holds what the tool printed, so callers running many jobs in parallel can
// report each failure on its own.
type ToolError struct {
	Tool   string
	Err    error
	Stderr string
}

func (e *ToolError) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("%s: %v", e.Tool, e.Err)
	}
	return fmt.Sprintf("%s: %v\n%s", e.Tool, e.Err, e.Stderr)
}

func (e *ToolError) Unwrap() error { return e.Err }

// lookTool returns the path of the first of names found on PATH.
func lookTool(names ...string) (string, error) {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", fmt.Errorf("%w: %s", ErrToolMissing, strings.Join(names, " or "))
}

// run executes tool with args, capturing its output. It is killed if ctx is
// cancelled.
func run(ctx context.Context, tool string, args ...string) error {
	cmd := exec.CommandContext(ctx, tool, args...)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Run(); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			err = ctxErr
		}
		return &ToolError{Tool: tool, Err: err, Stderr: strings.TrimSpace(output.String())}
	}
	return nil
}
