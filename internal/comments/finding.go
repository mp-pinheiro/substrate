package comments

import "fmt"

type Finding struct {
	Name     string
	Line     int
	Rule     string
	Text     string
	identity string
}

func (f Finding) sameDiagnostic(other Finding) bool {
	return f.Name == other.Name && f.Line == other.Line && f.Rule == other.Rule && f.Text == other.Text
}

func (f Finding) String() string {
	return fmt.Sprintf("%s:%d: %s: %s", f.Name, f.Line, f.Rule, f.Text)
}

func NewFindings(current, prior []Finding) []Finding {
	if len(prior) == 0 {
		return current
	}
	type key struct{ rule, text string }
	remaining := make(map[key]int, len(prior))
	for _, f := range prior {
		remaining[key{f.Rule, f.identity}]++
	}
	var introduced []Finding
	for _, f := range current {
		k := key{f.Rule, f.identity}
		if remaining[k] > 0 {
			remaining[k]--
			continue
		}
		introduced = append(introduced, f)
	}
	return introduced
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
