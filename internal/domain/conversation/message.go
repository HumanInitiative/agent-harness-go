// Package conversation holds the pure, framework-agnostic vocabulary of a
// chat conversation: a message and who authored it.
//
// This package must never import Genkit, an HTTP framework, or any adapter
// package — it is the language the rest of the harness speaks internally,
// independent of which model SDK or transport happens to be plugged in.
package conversation

// Role identifies who authored a Message.
type Role string

const (
	// RoleUser is a message from the human (or calling system) driving the
	// conversation.
	RoleUser Role = "user"
	// RoleAssistant is a message produced by the model.
	RoleAssistant Role = "assistant"
)

// Message is one turn of a conversation. ToolSummary optionally carries a
// compact, PII-safe summary of tools invoked during an assistant turn (tool
// names and safe key identifiers, never raw web content).
type Message struct {
	Role        Role
	Content     string
	ToolSummary string
}
