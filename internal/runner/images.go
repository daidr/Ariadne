package runner

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"slices"

	"github.com/daidr/Ariadne/internal/files"
	"github.com/daidr/Ariadne/internal/rpc"
	"github.com/daidr/Ariadne/internal/transcript"
	"github.com/daidr/Ariadne/sdk"
)

type imageKey struct {
	id, digest string
}

// prepareImages separates the logical transcript from each wire delivery.
// HTTP reuses encoded data only within the current turn and projected history.
// Native sessions load a suffix after checking their live or saved prefix.
func (turn *turn) prepareImages(ctx context.Context, req *sdk.Request, messages []transcript.Message, native, requireResume bool) error {
	var ids []string
	seen := map[string]bool{}
	for _, msg := range messages {
		for _, a := range msg.Images {
			if !seen[a.FileID] {
				ids = append(ids, a.FileID)
				seen[a.FileID] = true
			}
		}
	}
	req.Messages = transcript.WithImageData(messages, nil)
	if native {
		req.Native = &sdk.NativeInput{RequireResume: requireResume}
	}
	if len(ids) == 0 {
		turn.imageCache = nil
		return nil
	}
	store := files.Store{Events: turn.Repository.Store}
	info, err := store.AttachmentMetadata(ctx, turn.conversation.ProjectID, ids)
	if err != nil {
		return err
	}
	if native {
		keys := make([][]string, len(messages))
		for i, msg := range messages {
			for _, a := range msg.Images {
				ref := info[a.FileID]
				keys[i] = append(keys[i], a.FileID+":"+ref.Digest+":"+ref.MIME)
			}
		}
		req.Native.ImageKeys = keys
		req.Native.LoadImages = func(ctx context.Context, from int) []sdk.Message {
			return turn.loadImages(ctx, store, messages[from:], info, true)
		}
	} else {
		req.Messages = turn.loadImages(ctx, store, messages, info, false)
	}
	return nil
}

// Summary requests and other bounded, non-session projections.
func (turn *turn) withImages(ctx context.Context, messages []transcript.Message) []sdk.Message {
	var req sdk.Request
	if err := turn.prepareImages(ctx, &req, messages, false, false); err != nil {
		return transcript.WithImageData(messages, func(transcript.Attachment) (sdk.Image, bool) { return sdk.Image{}, false })
	}
	return req.Messages
}

func (turn *turn) loadImages(ctx context.Context, store files.Store, messages []transcript.Message, info map[string]files.AttachmentInfo, native bool) []sdk.Message {
	// A single native seed or callback can carry all images. Reserve space
	// for the JSON envelope, tool wrappers and text before base64 encoding.
	var left int64
	if native {
		meta, _ := json.Marshal(messages)
		wire := max(0, rpc.MaxMessageBytes-len(meta)-(1<<20)-len(messages)*256)
		left = min(24<<20, int64(wire/4*3))
	}
	selected := slices.Clone(messages)
	for i := len(selected) - 1; i >= 0; i-- {
		msg := &selected[i]
		var kept []transcript.Attachment
		for j := len(msg.Images) - 1; j >= 0; j-- {
			a := msg.Images[j]
			ref, ok := info[a.FileID]
			switch {
			// HTTP has already budgeted each occurrence using the recorded size.
			case !ok || !files.IsImage(ref.MIME) || ref.MIME != a.MIME || ref.Size <= 0 || ref.Size > 5<<20 || (!native && ref.Size != a.Size):
				msg.Content += "\n[image \"" + a.Name + "\" could not be read]"
			case native && ref.Size > left:
				msg.Content += "\n[image \"" + a.Name + "\" was omitted because of the total image size limit]"
			default:
				kept = append(kept, a)
				if native {
					left -= ref.Size
				}
			}
		}
		slices.Reverse(kept)
		msg.Images = kept
	}
	cache := map[imageKey]sdk.Image{}
	out := transcript.WithImageData(selected, func(a transcript.Attachment) (sdk.Image, bool) {
		ref := info[a.FileID]
		key := imageKey{a.FileID, ref.Digest}
		if img, ok := cache[key]; ok {
			return img, true
		}
		if !native {
			if img, ok := turn.imageCache[key]; ok {
				cache[key] = img
				return img, true
			}
		}
		file, err := store.Read(ctx, a.FileID)
		if err != nil || file.MIME != ref.MIME || int64(len(file.Data)) != ref.Size {
			return sdk.Image{}, false
		}
		sum := sha256.Sum256(file.Data)
		if hex.EncodeToString(sum[:]) != ref.Digest {
			return sdk.Image{}, false
		}
		img := sdk.Image{MIME: file.MIME, Data: base64.StdEncoding.EncodeToString(file.Data)}
		cache[key] = img
		return img, true
	})
	if !native {
		turn.imageCache = cache
	}
	return out
}
