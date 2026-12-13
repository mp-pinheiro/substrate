package comments

import (
	"fmt"

	"github.com/mp-pinheiro/substrate/internal/config"
)

type Finding struct {
	Name     string
	Line     int
	Rule     string
	Text     string
	Mode     config.Mode
	span     int
	identity string
}

func (f Finding) sameDiagnostic(other Finding) bool {
	return f.Name == other.Name && f.Line == other.Line && f.Rule == other.Rule && f.Text == other.Text
}

func (f Finding) String() string {
	return fmt.Sprintf("%s:%d: %s: %s", f.Name, f.Line, f.Rule, f.Text)
}

// InfrastructureError mirrors the detector's fail-closed exit codes (>=2):
// callers must not treat a scan as clean when this is returned.
type InfrastructureError struct {
	Code int
	Err  error
}

func (e *InfrastructureError) Error() string { return e.Err.Error() }
func (e *InfrastructureError) Unwrap() error { return e.Err }

func infraErrf(format string, a ...any) *InfrastructureError {
	return &InfrastructureError{Code: 3, Err: fmt.Errorf(format, a...)}
}
