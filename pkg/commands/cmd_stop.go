package commands

import (
	"context"
)

func stopCommand() Definition {
	return Definition{
		Name:        "stop",
		Description: "Stop the current task",
		Usage:       "/stop",
		Handler: func(_ context.Context, req Request, rt *Runtime) error {
			if rt == nil || rt.StopActiveTurn == nil {
				return req.Reply(unavailableMsg)
			}

			result, err := rt.StopActiveTurn()
			if err != nil {
				return req.Reply("Failed to stop task: " + err.Error())
			}
			if result.Suppress {
				// The turn is already delivering its answer — stay silent so no
				// redundant message is sent next to it.
				return nil
			}

			return req.Reply(FormatStopReply(result))
		},
	}
}

// FormatStopReply renders a user-facing reply for a stop request. A stopped
// task gets the concise lowercase `interrupted` wrapped in inline code
// (monospace): the Telegram stop button renders this in place of itself in the
// working message (the turn-log final), so there is no separate "Task stopped …
// was canceled" notice anymore. An empty string means no reply should be sent
// (see StopResult.Suppress).
func FormatStopReply(result StopResult) string {
	if result.Suppress {
		return ""
	}
	if !result.Stopped {
		return "No active task to stop."
	}
	return "`interrupted`"
}