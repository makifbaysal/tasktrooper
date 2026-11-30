package domain

// ExecutorRouted reports whether a server sends t, an API-key provider, to a
// member's computer instead of running its loop itself. No server of this
// edition does; the hosted one redefines this file.
func ExecutorRouted(LLMProviderType) bool { return false }

// ExecutorProviderID is the id a member's computer knows a provider by when
// the desktop hands its keys to the runner and executor.
func ExecutorProviderID(t LLMProviderType) string { return string(t) }
