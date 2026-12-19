package transcript

import (
	"encoding/base64"
	"strings"
)

// ImageLimits is the HTTP request policy recorded with each call. Zero values
// mean no learned count cap and the default inline image budget.
type ImageLimits struct {
	Count        int `json:"count,omitempty"`
	EncodedBytes int `json:"encodedBytes,omitempty"`
}

const (
	imageBytesTrigger = 25 << 20
	imageBytesTarget  = 15 << 20
)

// Replay the same cuts in chronological order on every projection. A newest-N
// scan would move the first changed message on every call, invalidating the
// prompt cache even when the new image is tiny.
func (limits ImageLimits) apply(messages []Message) {
	trigger, target := imageBytesTrigger, imageBytesTarget
	if limits.EncodedBytes > 0 && limits.EncodedBytes < trigger {
		trigger = limits.EncodedBytes
		target = trigger / 2
	}
	var sizes []int
	cut, total := 0, 0
	for _, msg := range messages {
		for _, file := range msg.Images {
			n := base64.StdEncoding.EncodedLen(int(max(file.Size, 0)))
			sizes = append(sizes, n)
			total += n
			overBytes := total > trigger
			overCount := limits.Count > 0 && len(sizes)-cut > limits.Count
			if !overBytes && !overCount {
				continue
			}
			// A 413 can put the target below the newest image's own size.
			// Never silently retry a visual task with no images at all.
			for cut < len(sizes)-1 && ((overBytes && total > target) ||
				(overCount && len(sizes)-cut > max(1, limits.Count*3/4))) {
				total -= sizes[cut]
				cut++
			}
		}
	}
	for i := range messages {
		if cut == 0 {
			break
		}
		msg := &messages[i]
		n := min(len(msg.Images), cut)
		if n == 0 {
			continue
		}
		var notes strings.Builder
		for _, file := range msg.Images[:n] {
			notes.WriteString("\n[image \"" + Defang(file.Name) + "\" omitted to reduce the request size")
			if file.FileID != "" {
				notes.WriteString(". Use read_attachment with fileId " + Defang(file.FileID) + " to view it again")
			}
			notes.WriteString("]")
		}
		msg.Content += notes.String()
		msg.Images = msg.Images[n:]
		cut -= n
	}
}
