// Package schema defines shared data structures for Antigravity CLI transcripts, persisted token events, and watcher status.
package schema

import (
	"time"
)

// TranscriptLine represents a single JSON line from a conversation transcript.jsonl file.
type TranscriptLine struct {
	// StepIndex is the zero-based index of the step within the conversation transcript.
	StepIndex int `json:"step_index"`

	// Source identifies the origin of the transcript entry (for example, model or user).
	Source string `json:"source"`

	// Type indicates the transcript entry kind.
	Type string `json:"type"`

	// Status records the execution state of the step.
	Status string `json:"status"`

	// CreatedAt is the RFC 3339 timestamp string recorded for the transcript step.
	CreatedAt string `json:"created_at"`

	// Model is the model identifier associated with the step.
	Model string `json:"model,omitempty"`

	// InputTokens is the number of non-cached prompt input tokens consumed by the step.
	InputTokens int64 `json:"input_tokens"`

	// CacheReadTokens is the number of cached prompt tokens read by the step.
	CacheReadTokens int64 `json:"cache_read_tokens"`

	// OutputTokens is the number of generated output tokens produced by the step.
	OutputTokens int64 `json:"output_tokens"`
}

// TokenEvent represents a persisted token usage event derived from a transcript step.
type TokenEvent struct {
	// ConversationID identifies the conversation containing the transcript step.
	ConversationID string `json:"conversation_id"`

	// StepIndex is the zero-based index of the step within the conversation transcript.
	StepIndex int `json:"step_index"`

	// EventHash is the SHA-256 hex digest of the trimmed raw JSONL transcript line,
	// used to deduplicate verbatim ancestor steps copied into forked conversations.
	EventHash string `json:"event_hash"`

	// CreatedAt is the parsed timestamp when the token event occurred.
	CreatedAt time.Time `json:"created_at"`

	// Model is the model identifier associated with the token event.
	Model string `json:"model"`

	// InputTokens is the number of non-cached input tokens recorded for the event.
	InputTokens int64 `json:"input_tokens"`

	// CacheReadTokens is the number of cache-read tokens recorded for the event.
	CacheReadTokens int64 `json:"cache_read_tokens"`

	// OutputTokens is the number of output tokens recorded for the event.
	OutputTokens int64 `json:"output_tokens"`

	// TotalTokens is the sum of input, cache-read, and output tokens for the event.
	TotalTokens int64 `json:"total_tokens"`
}

// WatcherStatus summarizes the runtime and storage health of the watcher daemon.
type WatcherStatus struct {
	// LeaderPID is the OS process ID of the active watcher leader process.
	LeaderPID int `json:"leader_pid"`

	// StartedAt is the timestamp when the active watcher leader started.
	StartedAt time.Time `json:"started_at"`

	// Version is the semantic version reported by the watcher daemon.
	Version string `json:"version,omitempty"`

	// DBPath is the filesystem path to the SQLite database used by the watcher.
	DBPath string `json:"db_path"`

	// BrainDir is the root directory scanned for conversation transcripts.
	BrainDir string `json:"brain_dir"`

	// TokenEventCount is the total number of persisted token events in the database.
	TokenEventCount int64 `json:"token_event_count"`

	// CommandUsageCount is the total number of persisted /tokens command usage events in the database.
	CommandUsageCount int64 `json:"command_usage_count"`

	// TrackedFiles is the number of transcript files currently tracked with byte offsets.
	TrackedFiles int64 `json:"tracked_files"`

	// LastTokenEventAt is the timestamp of the most recent token event, if any exist.
	LastTokenEventAt *time.Time `json:"last_token_event_at"`

	// LastScanAt is the timestamp of the most recent completed transcript scan, if any.
	LastScanAt *time.Time `json:"last_scan_at,omitempty"`

	// KnownModels lists top model names observed in persisted token events.
	KnownModels []string `json:"known_models,omitempty"`
}

// CommandUsageEvent records an invocation of the /tokens command observed by a PreInvocation or PostInvocation hook.
type CommandUsageEvent struct {
	// RecordedAt is the UTC timestamp when the command usage event was recorded.
	RecordedAt time.Time `json:"recorded_at"`

	// ConversationID identifies the conversation in which the command was invoked.
	ConversationID string `json:"conversation_id"`

	// HookEvent identifies the hook lifecycle event (for example, PreInvocation or PostInvocation).
	HookEvent string `json:"hook_event"`

	// Command is the slash command name (for example, /tokens).
	Command string `json:"command"`

	// Args contains the raw argument string passed with the command.
	Args string `json:"args"`

	// ModelName is the active model identifier reported by the hook payload, if any.
	ModelName string `json:"model_name,omitempty"`

	// InvocationNum is the 1-based or hook-reported invocation counter within the conversation.
	InvocationNum int `json:"invocation_num"`

	// ShortCircuited reports whether the PreInvocation hook terminated the turn at 0 LLM tokens.
	ShortCircuited bool `json:"short_circuited"`

	// DurationMS is the hook execution duration in milliseconds.
	DurationMS int64 `json:"duration_ms"`

	// Error holds any error message encountered while handling the hook, if non-empty.
	Error string `json:"error,omitempty"`
}

// HookInput represents the camelCase protojson payload passed on stdin to agy PreInvocation and PostInvocation hooks.
type HookInput struct {
	// ConversationID identifies the active conversation.
	ConversationID string `json:"conversationId"`

	// LastUserInput is the raw user prompt or slash command text that triggered the invocation.
	LastUserInput string `json:"lastUserInput"`

	// HookEventName identifies the hook event being dispatched (for example, PreInvocation or PostInvocation).
	HookEventName string `json:"hookEventName"`

	// ModelName is the model configured for the invocation.
	ModelName string `json:"modelName"`

	// InvocationNum is the invocation sequence number within the conversation.
	InvocationNum int `json:"invocationNum"`

	// InitialNumSteps is the number of trajectory steps present before the invocation.
	InitialNumSteps int `json:"initialNumSteps"`

	// CWD is the working directory of the agy session.
	CWD string `json:"cwd"`
}

// HookOutput represents the camelCase protojson response printed on stdout by agy PreInvocation and PostInvocation hooks.
type HookOutput struct {
	// InjectSteps lists synthetic trajectory steps to inject into the conversation.
	InjectSteps []HookInjectStep `json:"injectSteps,omitempty"`

	// TerminationBehavior controls whether the hook short-circuits further model execution.
	TerminationBehavior string `json:"terminationBehavior,omitempty"`
}

// HookInjectStep represents a single step injected into the conversation trajectory by a hook.
type HookInjectStep struct {
	// UserMessage renders text directly to the user for this injected step.
	UserMessage string `json:"userMessage,omitempty"`

	// SystemMessage holds the optional systemMessage step payload to inject.
	SystemMessage *HookSystemMessage `json:"systemMessage,omitempty"`
}

// HookSystemMessage represents a systemMessage step payload; setting Metadata["user_markdown"]
// renders markdown inline to the user while SystemMessage="" sends nothing to the model.
type HookSystemMessage struct {
	// SystemMessage is the text sent to the model (empty when rendering only to the user).
	SystemMessage string `json:"systemMessage"`

	// Metadata attaches key-value attributes such as "user_markdown" for inline UI rendering.
	Metadata map[string]string `json:"metadata,omitempty"`
}
