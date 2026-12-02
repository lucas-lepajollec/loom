package agentengine

// Antigravity keeps each conversation in a SQLite database under
// ~/.gemini/antigravity-cli/conversations. Reading it is implemented in
// antigravity_db.go; until a conversation is identified the terminal is
// the view.
func (e *Engine) trackAntigravity(rs *runtimeSession) {}

func (e *Engine) antigravityConversation(rs *runtimeSession) ([]Block, error) {
	return []Block{}, nil
}
