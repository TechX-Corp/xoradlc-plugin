package cursor

// AgentEmail returns nil; Cursor hook stdin may carry user_email (see usage.HookPayload).
func AgentEmail() *string { return nil }