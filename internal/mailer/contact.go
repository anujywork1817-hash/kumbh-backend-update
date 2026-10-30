package mailer

import "sync"

var (
	contactMu sync.RWMutex
	contactFn func() (email, phone string)
)

// SetContactProvider registers how emails look up the current support email and
// phone (read from the admin Settings), so templates never hard-code them.
func SetContactProvider(fn func() (email, phone string)) {
	contactMu.Lock()
	defer contactMu.Unlock()
	contactFn = fn
}

// SupportContact returns the current support email and phone, or empty strings
// when none are configured.
func SupportContact() (string, string) {
	contactMu.RLock()
	fn := contactFn
	contactMu.RUnlock()
	if fn == nil {
		return "", ""
	}
	return fn()
}
