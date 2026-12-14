// Package durable opens the live Pi Durable runtime and provides access to its
// conversations and committed history.
package durable

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	core "github.com/dector/pwk/server/internal/durableruntime"
)

// ProviderConfig selects a model at an OpenAI-compatible provider. BaseURL
// (including any API path prefix) and Model are required. APIKey is optional.
type ProviderConfig = core.ProviderConfig

// Options selects the storage and default provider for a runtime. Do not share
// DataDir with another open Runtime. Close the first one before reopening.
type Options struct {
	DataDir  string
	Provider ProviderConfig
}

// ConversationConfig supplies agent settings independently of storage identity.
// WorkingDirectory, if set, must be absolute. ThinkingLevel defaults to "off".
type ConversationConfig struct {
	WorkingDirectory string
	Instructions     string
	ThinkingLevel    string
}

// Runtime owns conversation activations opened against one data directory.
type Runtime struct {
	engine *core.Worker
	model  string
	base   string
}

// Open opens a runtime with explicit storage and provider settings. It does not
// discover providers or activate conversations until OpenConversation is called.
// Canceling ctx shuts down the runtime; Close waits for its stores to close.
func Open(ctx context.Context, options Options) (*Runtime, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	provider := options.Provider
	provider.Model = strings.TrimSpace(provider.Model)
	if provider.Model == "" {
		return nil, &Error{Code: "configuration", Message: "provider model is required"}
	}
	engine, err := core.OpenStandalone(ctx, options.DataDir, provider)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(provider.BaseURL), "/")
	return &Runtime{engine: engine, model: provider.Model, base: base}, nil
}

// OpenConversation activates the conversation stored under key, creating it if
// needed. The key is stable across runtime lifetimes; the handle is not.
// Each key names a separate Pi Durable session with one root conversation.
func (r *Runtime) OpenConversation(ctx context.Context, key string, config ConversationConfig) (*Conversation, error) {
	id, err := routeID(key)
	if err != nil {
		return nil, err
	}
	if config.ThinkingLevel == "" {
		config.ThinkingLevel = "off"
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c, err := r.engine.OpenConversation(ctx, id, core.Config{
		Provider: "openai-compatible", Model: r.model, BaseURL: r.base,
		CWD: config.WorkingDirectory, SystemPrompt: config.Instructions, ThinkingLevel: config.ThinkingLevel,
	})
	if err != nil {
		return nil, err
	}
	return &Conversation{active: c}, nil
}

// CommittedHistory reads a saved conversation without activating it or
// contacting its provider. A missing conversation has no entries.
func (r *Runtime) CommittedHistory(key string) EntryReader {
	id, err := routeID(key)
	if err != nil {
		return failedEntryReader{err}
	}
	return r.engine.CommittedHistory(id, "")
}

// Close stops the runtime and releases its stores. It is safe to call again.
func (r *Runtime) Close() error { return r.engine.Close() }

func routeID(key string) (string, error) {
	if key == "" {
		return "", &Error{Code: "configuration", Message: "conversation key is required"}
	}
	hash := sha256.Sum256([]byte(key))
	return hex.EncodeToString(hash[:]), nil
}

type failedEntryReader struct{ err error }

func (r failedEntryReader) Entries(context.Context, EntryQuery, int, EntryCursor) (EntryPage, error) {
	return EntryPage{}, r.err
}
