package lifecycle

import "os"

func (e *Engine) End(session string) Result {
	path := e.statePath(session)
	if e.blockedEnabled() {
		defer lockLedger(path)()
	}
	_ = os.Remove(path)
	return Result{Code: 0}
}
