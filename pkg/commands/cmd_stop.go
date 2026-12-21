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

			return req.Reply(FormatStopReply(result))
		},
	}
}

// FormatStopReply renders a user-facing reply for a stop request. A stopped
// task gets the concise "Stopped": the Telegram stop button renders this in
// place of itself in the working message (the turn-log final), so there is no
// separate "Task stopped … was canceled" notice anymore.
func FormatStopReply(result StopResult) string {
	if !result.Stopped {
		return "No active task to stop."
	}
	return "Stopped"
}