package agent

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/commands"
	"github.com/sipeed/picoclaw/pkg/logger"
)

func (al *AgentLoop) tryHandleStopCommand(
	ctx context.Context,
	msg bus.InboundMessage,
	sessionKey string,
) bool {
	cmdName, ok := commands.CommandName(msg.Content)
	if !ok || cmdName != "stop" {
		return false
	}

	result, err := al.stopActiveTurnForSession(sessionKey)
	logger.InfoCF("agent", "DIAG tryHandleStopCommand", map[string]any{
		"session_key": sessionKey,
		"stopped":     result.Stopped,
		"err":         err,
	})

	// This function is only called when loaded=true (another turn already
	// claimed this session). If stopActiveTurnForSession found a pending
	// placeholder but didn't stop it, that placeholder belongs to the other
	// message's worker which hasn't started yet — arm a pending stop so the
	// worker will bail when it checks before running.
	if err == nil && !result.Stopped && !result.Suppress {
		if ts := al.getActiveTurnState(sessionKey); ts != nil {
			snap := ts.snapshot()
			if strings.HasPrefix(snap.TurnID, pendingTurnPrefix) {
				al.markPendingStop(sessionKey)
				result.Stopped = true
			}
		}
	}

	if result.Suppress {
		// The turn is already delivering its final answer. An "Interrupted" message
		// would be a redundant second message next to the answer — stay silent.
		return true
	}

	reply := commands.FormatStopReply(result)
	if err != nil {
		reply = "Failed to stop task: " + err.Error()
	}

	if al.channelManager != nil {
		al.channelManager.InvokeTypingStop(msg.Channel, msg.ChatID)
	}
	al.resetMessageToolRound(sessionKey)
	al.PublishResponseIfNeeded(ctx, msg.Channel, msg.ChatID, sessionKey, reply)
	return true
}

func (al *AgentLoop) stopActiveTurnForSession(sessionKey string) (commands.StopResult, error) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return commands.StopResult{}, fmt.Errorf("session key is required")
	}

	result := commands.StopResult{}
	cleared := al.clearSteeringMessagesForScope(sessionKey)
	al.clearPendingSkills(sessionKey)

	ts := al.getActiveTurnState(sessionKey)
	var phase string
	if ts != nil {
		phase = string(ts.currentPhase())
	}
	logger.InfoCF("agent", "DIAG stopActiveTurnForSession", map[string]any{
		"session_key":      sessionKey,
		"turn_state_found": ts != nil,
		"phase":            phase,
		"cleared_steering": cleared,
	})
	if ts == nil {
		result.Stopped = cleared > 0
		return result, nil
	}

	// If the turn is already finalizing/completed, its final answer is being
	// (or has just been) delivered. Stopping is too late to prevent it, and an
	// "Interrupted" reply would arrive as a redundant second message next to the
	// answer. Suppress the reply entirely and leave the turn alone (no hard
	// abort, so the delivered answer is not rolled back from history).
	if phase := ts.currentPhase(); phase == TurnPhaseFinalizing || phase == TurnPhaseCompleted {
		result.Suppress = true
		return result, nil
	}

	snap := ts.snapshot()
	result.TaskName = snap.UserMessage

	if strings.HasPrefix(snap.TurnID, pendingTurnPrefix) {
		// A pending placeholder means this session is either idle (our own
		// placeholder from the /stop command) or another message is queued but
		// hasn't started yet. In both cases, we don't arm a pending stop here;
		// the caller (tryHandleStopCommand) handles the "another message queued"
		// case explicitly, since it knows loaded=true.
		return result, nil
	}

	// Bump the session's stop counter BEFORE the abort: the aborted worker
	// unwinds as soon as the context is canceled (possibly while HardAbort is
	// still finishing), and its final publication must observe the bump to
	// suppress itself. The «Interrupted» reply owns closing the working
	// message in place.
	al.stopSeqFor(sessionKey).Add(1)

	if err := al.HardAbort(sessionKey); err != nil {
		if al.getActiveTurnState(sessionKey) == nil {
			result.Stopped = cleared > 0
			return result, nil
		}
		return commands.StopResult{}, err
	}

	result.Stopped = true
	return result, nil
}

func (al *AgentLoop) markPendingStop(sessionKey string) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return
	}
	al.pendingStops.Store(sessionKey, struct{}{})
}

// stopSeqFor returns the session's stop counter, creating it on first use.
// The counter is bumped when a stop hard-aborts the session's active turn;
// turn workers compare it against their start-time snapshot to detect a stop
// that happened while they were running (see runTurnWithSteering).
func (al *AgentLoop) stopSeqFor(sessionKey string) *atomic.Uint64 {
	if v, ok := al.stopSeqs.Load(sessionKey); ok {
		return v.(*atomic.Uint64)
	}
	v, _ := al.stopSeqs.LoadOrStore(sessionKey, new(atomic.Uint64))
	return v.(*atomic.Uint64)
}

// isStopButtonPress reports whether the inbound message is a press of the
// Telegram «Стоп» inline button (command-prefixed callback data carrying the
// suppress_placeholder marker), as opposed to a typed "/stop" text command.
// Button presses act on the message they were pressed on: when no turn is
// running anymore, the press is silently dropped instead of replying "No
// active task to stop." — the channel already acknowledged the callback.
func isStopButtonPress(msg bus.InboundMessage) bool {
	if strings.TrimSpace(msg.Context.Raw["suppress_placeholder"]) != "1" {
		return false
	}
	cmdName, ok := commands.CommandName(msg.Content)
	return ok && cmdName == "stop"
}

func (al *AgentLoop) takePendingStop(sessionKey string) bool {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return false
	}
	_, ok := al.pendingStops.LoadAndDelete(sessionKey)
	return ok
}

func (al *AgentLoop) resetMessageToolRound(sessionKey string) {
	if strings.TrimSpace(sessionKey) == "" {
		return
	}
	if registry := al.GetRegistry(); registry != nil {
		if agent := registry.GetDefaultAgent(); agent != nil {
			if tool, ok := agent.Tools.Get("message"); ok {
				if resetter, ok := tool.(interface{ ResetSentInRound(sessionKey string) }); ok {
					resetter.ResetSentInRound(sessionKey)
				}
			}
		}
	}
}
