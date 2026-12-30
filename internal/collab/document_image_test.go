package collab

import (
	"reflect"
	"strings"
	"testing"

	"github.com/antst/go-yjs/crdt"
)

func TestDocumentImageRoundTrip(t *testing.T) {
	t.Parallel()
	const source = `正文

![山景](/api/files/fil_mountains "清晨")

` + "```ref\n{\"artifactId\":\"art_board\"}\n```\n"
	doc, err := Load("document", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Destroy()
	if err := UpdateDocument(doc, source, "agent"); err != nil {
		t.Fatal(err)
	}
	root := doc.GetMap("document")
	keys := orderedKeys(root, "order")
	if len(keys) != 3 || stringField(root.Get(keys[2]).(*crdt.YMap), "type") != "ref" {
		t.Fatalf("expected text, image and reference: %v", root.ToJSON())
	}
	image := root.Get(keys[1]).(*crdt.YMap)
	props := image.Get("props").(*crdt.YMap)
	if stringField(image, "type") != "image" || stringField(props, "alt") != "山景" || stringField(props, "caption") != "清晨" || stringField(props, "src") != "/api/files/fil_mountains" {
		t.Fatalf("image: %v", image.ToJSON())
	}
	if got, err := ReadDocument(doc); err != nil || !strings.Contains(got, `![山景](/api/files/fil_mountains "清晨")`) {
		t.Fatalf("markdown: %s, %v", got, err)
	}
	const caption = `清晨 "A & B" <img src="bad">`
	props.Set("width", 62.5)
	props.Set("caption", caption)
	stored, err := ReadDocument(doc)
	if err != nil || strings.Contains(stored, `<img src="bad">`) || !strings.Contains(stored, `style="width: 62.5%"`) {
		t.Fatalf("resized image: %s, %v", stored, err)
	}
	if err := UpdateDocument(doc, strings.Replace(stored, "正文", "编辑后", 1), "agent"); err != nil {
		t.Fatal(err)
	}
	if root.Get(keys[1]) != image || stringField(props, "caption") != caption || props.Get("width") != 62.5 {
		t.Fatalf("changed image after surrounding edit: %v", root.ToJSON())
	}
	if got, err := normalizeDocument(stored); err != nil || got != stored {
		t.Fatalf("reopened: %s, %v", got, err)
	}
}

func TestDocumentImagesInMarkdown(t *testing.T) {
	t.Parallel()
	source := "前文\n![a][attachment]\n![b](/api/files/fil_b)\n后文\n\n[attachment]: /api/files/fil_a\n\n`![example](url)`\n\n```md\n![demo](url)\n```"
	srcs, err := ValidateDocument(source)
	if err != nil || !reflect.DeepEqual(srcs, map[string]bool{"/api/files/fil_a": true, "/api/files/fil_b": true}) {
		t.Fatalf("sources: %v, %v", srcs, err)
	}
	got, err := normalizeDocument(source)
	if err != nil || !strings.HasPrefix(got, "前文\n\n![a](/api/files/fil_a)\n\n![b](/api/files/fil_b)\n\n后文") {
		t.Fatalf("mixed paragraph: %s, %v", got, err)
	}
	for _, src := range []string{"", "javascript:alert(1)", "data:text/html,hello", "java\nscript:alert(1)"} {
		if got := renderDocumentImage(contentObject{"src": src}); got != "" {
			t.Errorf("unsafe or unfinished image saved: %s", got)
		}
	}
}
