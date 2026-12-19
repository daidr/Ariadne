package runner

import (
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/daidr/Ariadne/internal/settings"
	"github.com/daidr/Ariadne/internal/transcript"
	"github.com/daidr/Ariadne/sdk"
)

// A provider can front several incompatible routes. Share only explicit,
// request-wide count caps. Guesses and body-size failures depend on the
// rest of the conversation and expire when it is compacted.
type imageLimitState struct {
	mu       sync.Mutex
	counts   lruMap[int]
	sessions lruMap[map[string]transcript.ImageLimits]
}

func imageRoute(model *settings.ResolvedModel) string {
	base, _ := model.Settings["baseUrl"].(string)
	return model.Provider.Kind + "\x00" + model.Model + "\x00" + strings.TrimRight(base, "/")
}

func (state *imageLimitState) limits(conversation, route string) transcript.ImageLimits {
	state.mu.Lock()
	defer state.mu.Unlock()
	session, _ := state.sessions.get(conversation)
	limits := session[route]
	if count, ok := state.counts.get(route); ok && (limits.Count == 0 || count < limits.Count) {
		limits.Count = count
	}
	return limits
}

func (state *imageLimitState) clear(conversation string) {
	state.mu.Lock()
	defer state.mu.Unlock()
	state.sessions.delete(conversation)
}

var (
	imageCountCaps = []*regexp.Regexp{
		regexp.MustCompile(`(?i)\b(?:at most|up to|maximum of|max(?:imum)?|limit of|more than)\s+(\d+)\s+(?:input )?images?\b`),
		regexp.MustCompile(`(?i)\bmax(?:imum)? (?:allowed )?(?:number of )?(?:input )?images?(?: (?:per|in a) (?:request|message|turn))?(?: is| of)?[: (]+(\d+)\b`),
		regexp.MustCompile(`(?i)\b(?:too many (?:images|image blocks)|image count|number of images|image limit)\b.{0,60}?(?:max(?:imum)?(?: allowed)?(?: of| is)?|limit(?: of)?|>)[: (]*(\d+)\b`),
		regexp.MustCompile(`(?i)\b(?:images|image blocks)[: ]+\d+\s*>\s*(\d+)\b`),
	}
	tooManyImages = regexp.MustCompile(`(?i)\b(?:too many (?:input )?(?:images|image blocks)|too_many_images|image count (?:exceeds|limit)|image limit exceeded|dimensions exceed .{0,40}for many-image requests)\b`)
	scopedImages  = regexp.MustCompile(`(?i)\b(?:(?:per|in a|single) (?:message|turn)|pixels?|dimensions?|width|height)\b`)
)

// Only retry a rejected HTTP request with a strictly smaller image set.
// Don't turn an unsupported format, bad credentials, or context error into
// a sequence of increasingly incomplete requests.
func (state *imageLimitState) learn(conversation, route, detail string, messages []sdk.Message) bool {
	status, message, _ := strings.Cut(detail, ":")
	if status != "HTTP 413" && status != "HTTP 400" && status != "HTTP 422" {
		return false
	}
	var count, size int
	for _, msg := range messages {
		count += len(msg.Images)
		for _, image := range msg.Images {
			size += len(image.Data)
		}
	}
	if count < 2 {
		return false
	}

	state.mu.Lock()
	defer state.mu.Unlock()
	session, _ := state.sessions.get(conversation)
	limits := session[route]
	if status == "HTTP 413" {
		if size <= 1 {
			return false
		}
		if limits.EncodedBytes == 0 || size-1 < limits.EncodedBytes {
			limits.EncodedBytes = size - 1
		}
	} else {
		var limit int
		for _, pattern := range imageCountCaps {
			if match := pattern.FindStringSubmatch(message); match != nil {
				limit, _ = strconv.Atoi(match[1])
				break
			}
		}
		if limit > 0 && limit < count && !scopedImages.MatchString(message) {
			if previous, ok := state.counts.get(route); !ok || limit < previous {
				state.counts.set(route, limit)
			}
			return true
		}
		if limit <= 0 || limit >= count {
			if !tooManyImages.MatchString(message) {
				return false
			}
			limit = count / 2
		}
		if limits.Count == 0 || limit < limits.Count {
			limits.Count = limit
		}
	}
	if session == nil {
		session = make(map[string]transcript.ImageLimits)
	}
	session[route] = limits
	state.sessions.set(conversation, session)
	return true
}
