package trace

import (
	"slices"
	"strings"

	"github.com/daidr/Ariadne/internal/transcript"
)

// Only historical traces without imageLimits used the old sliding window.
// Keep this out of the live projection, including warm compaction requests.
func recordedMessages(entries []transcript.Entry, title func(string) string, options transcript.ChatOptions, call *RecordedCall) []transcript.Message {
	if !options.Images || options.NativeHistory || (call != nil && call.ImageLimits != nil) {
		return transcript.ToMessages(entries, title, options)
	}
	options.NativeHistory = true // get the unbounded logical history
	messages := transcript.ToMessages(entries, title, options)
	remaining, slots := int64(24<<20), 20
	for i := len(messages) - 1; i >= 0; i-- {
		msg := &messages[i]
		var notes []string
		var kept []transcript.Attachment
		for j := len(msg.Images) - 1; j >= 0; j-- {
			file := msg.Images[j]
			switch {
			case slots == 0:
				notes = append(notes, `[image "`+file.Name+`" was shown earlier and is no longer attached]`)
			case file.Size > remaining:
				notes = append(notes, `[image "`+file.Name+`" was omitted because of the total image size limit]`)
			default:
				kept = append(kept, file)
				remaining -= file.Size
				slots--
			}
		}
		if len(notes) > 0 {
			slices.Reverse(notes)
			slices.Reverse(kept)
			msg.Content += "\n" + strings.Join(notes, "\n")
			msg.Images = kept
		}
	}
	return messages
}
