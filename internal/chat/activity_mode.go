package chat

import "github.com/yousan/hataori/internal/activity"

func (f *FrontEnd) progressMode(scope string) activity.Mode {
	if m, ok := f.ProgressLogModes[scope]; ok {
		switch m {
		case activity.Streaming, activity.FinalOnly, activity.Off:
			return m
		default:
			return activity.Off // invalid internal policy fails closed
		}
	}
	if enabled, ok := f.ProgressLogs[scope]; ok && !enabled {
		return activity.Off
	}
	return activity.FinalOnly
}
