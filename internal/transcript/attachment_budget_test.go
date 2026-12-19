package transcript

import (
	"fmt"
	"strings"
	"testing"
)

func TestImageByteLimitKeepsNewestUpload(t *testing.T) {
	var entries []Entry
	for i := range 6 {
		id := fmt.Sprintf("fil_%d", i)
		entries = append(entries, Entry{"kind": "message", "seq": i, "message": map[string]any{
			"author": "user", "id": fmt.Sprintf("msg_%d", i),
			"attachments": []any{map[string]any{"fileId": id, "name": id + ".png", "mime": "image/png", "size": 5 << 20}},
		}})
	}
	messages := ToMessages(entries, nil, ChatOptions{Images: true})
	if len(messages[5].Images) != 1 || messages[5].Images[0].FileID != "fil_5" {
		t.Fatal("latest image was omitted")
	}
	if len(messages[0].Images) != 0 || !strings.Contains(messages[0].Content, "read_attachment with fileId fil_0") {
		t.Fatalf("old image was not explained and removed: %+v", messages[0])
	}
	var sum int64
	for _, message := range messages {
		for _, image := range message.Images {
			sum += image.Size
		}
	}
	// Each 5 MiB file is about 6.67 MiB inline. The 4th and 6th cross
	// 25 MiB, each time leaving the newest two below 15 MiB.
	if sum != 10<<20 {
		t.Fatalf("expected 10 MiB of newer images, got %d", sum)
	}
}

func TestInlineImageCutsAreStableBetweenThresholds(t *testing.T) {
	// Five files of exactly 5 MiB encoded fit. The sixth cuts to three
	// and the next two additions must leave that prefix unchanged.
	const raw = (5 << 20) / 4 * 3
	var messages []Message
	for i := range 11 {
		messages = append(messages, Message{Role: "tool", ToolCallID: fmt.Sprint(i), Content: "result",
			Images: []Attachment{{FileID: fmt.Sprint(i), Size: raw}}})
	}
	for n, want := range []int{1, 2, 3, 4, 5, 3, 4, 5, 3, 4, 5} {
		got := append([]Message(nil), messages[:n+1]...)
		ImageLimits{}.apply(got)
		for i, m := range got {
			removed := i < len(got)-want
			if (len(m.Images) == 0) != removed || strings.Contains(m.Content, "omitted") != removed ||
				m.ToolCallID != fmt.Sprint(i) || !strings.HasPrefix(m.Content, "result") {
				t.Fatalf("at %d images, item %d: %+v", n+1, i, m)
			}
		}
	}
	// Base64 padding on just one image is enough to cross the boundary.
	messages[4].Images[0].Size++
	ImageLimits{}.apply(messages[:5])
	if len(messages[2].Images) != 0 || len(messages[3].Images) != 1 || len(messages[4].Images) != 1 {
		t.Fatal("expected only two images to fit under the target")
	}
}

func TestLearnedImageLimitsInsideMessage(t *testing.T) {
	input := []Attachment{{Name: "a", Size: 3}, {Name: "b", Size: 3}, {Name: "c", Size: 3}, {Name: "d", Size: 3}, {Name: "e", Size: 3}}
	for _, tt := range []struct {
		limits ImageLimits
		want   string
	}{
		{ImageLimits{Count: 4}, "cde"},
		{ImageLimits{Count: 1}, "e"},
		{ImageLimits{EncodedBytes: 19}, "de"},
		{ImageLimits{EncodedBytes: 3}, "e"},
	} {
		msgs := []Message{{Role: "user", Images: input}}
		tt.limits.apply(msgs)
		var got string
		for _, file := range msgs[0].Images {
			got += file.Name
		}
		if got != tt.want {
			t.Errorf("%+v kept %s, want %s", tt.limits, got, tt.want)
		}
	}
}
