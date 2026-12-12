package loom

// CloudProvider holds a centralized cloud provider connection (endpoint, curated
// model list, optional keychain/sealed API key) used for balance monitoring and
// syncing/pushing cloud model configs into external agents.
type CloudProvider struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Endpoint       string         `json:"endpoint"`
	Model          string         `json:"model"`
	Models         []string       `json:"models,omitempty"`
	ContextWindows map[string]int `json:"context_windows,omitempty"`
	// Remember: the key is kept in the OS keychain or sealed service store.
	Remember bool `json:"remember,omitempty"`
	// Credentials are intentionally absent from this persistent record.
	Ready bool `json:"ready"`
}
