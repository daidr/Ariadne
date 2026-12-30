package collab

import (
	"context"
	"errors"
	"strings"

	"github.com/antst/go-yjs/crdt"
	"github.com/daidr/Ariadne/internal/files"
)

// ValidateAgentDocument checks raw tool input, including images that only
// appear in the HTML used by the read-only editor.
func ValidateAgentDocument(ctx context.Context, store files.Store, project, base, content string) error {
	if base != "" && !strings.ContainsAny(content, "!<") {
		return nil
	}
	sources, err := ValidateDocument(content)
	if err != nil {
		return err
	}
	var existing map[string]bool
	for src := range sources {
		if !strings.HasPrefix(src, "/api/files/") {
			existing, err = ValidateDocument(base)
			if err != nil {
				return err
			}
			break
		}
	}
	return checkImageSources(ctx, store, project, sources, existing)
}

func checkImageSources(ctx context.Context, store files.Store, project string, sources, existing map[string]bool) error {
	var ids []string
	for src := range sources {
		if id, ok := strings.CutPrefix(src, "/api/files/"); ok {
			ids = append(ids, id)
		} else if !existing[src] {
			return errors.New("embed project images as ![alt](/api/files/fil_...) in their own paragraph")
		}
	}
	if len(ids) == 0 {
		return nil
	}
	metadata, err := store.AttachmentMetadata(ctx, project, ids)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if info := metadata[id]; !files.IsImage(info.MIME) || info.Size > files.MaxImageBytes {
			return errors.New("the file must be an image of this project")
		}
	}
	return nil
}

func imageSources(blocks []documentBlock) map[string]bool {
	found := map[string]bool{}
	var visit func([]documentBlock)
	visit = func(list []documentBlock) {
		for _, block := range list {
			if block.kind == "image" {
				if src, _ := block.props["src"].(string); src != "" {
					found[src] = true
				}
			}
			visit(block.children)
		}
	}
	visit(blocks)
	return found
}

// Normalization and three-way merging can change Markdown semantics. Check
// the actual blocks about to be applied against the live document, before a
// transaction can reach the room or the draft's broadcast queue.
func (active *room) updateAgentDocument(ctx context.Context, doc *crdt.Doc, content string, origin any) error {
	validate := func(before, next []documentBlock) error {
		sources := imageSources(next)
		if len(sources) == 0 {
			return nil
		}
		store := files.Store{Events: active.owner.repo.Store}
		return checkImageSources(ctx, store, active.artifact.ProjectID, sources, imageSources(before))
	}
	return updateDocument(doc, content, origin, documentUpdateOptions{keepUploads: true, validate: validate})
}
