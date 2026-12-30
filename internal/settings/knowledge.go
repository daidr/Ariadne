package settings

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/daidr/Ariadne/internal/domainerr"
	"github.com/daidr/Ariadne/internal/textutil"
	"github.com/google/uuid"
)

// Personal entries stay beside instructions so conversion and restoration are
// a single atomic file replacement. Work() never includes these references.
type PersonalEntry struct {
	ID, Body            string
	Revision, UpdatedAt int64
	Recipients          []string
}

func (store *Store) PreviewInstructions() []PersonalEntry {
	var entries []PersonalEntry
	for index, body := range strings.Split(text(store.snapshot()["instructions"]), "\n") {
		if textutil.Trim(body) != "" {
			entries = append(entries, PersonalEntry{ID: "line:" + strconv.Itoa(index), Body: body})
		}
	}
	return entries
}

func (store *Store) PersonalKnowledge() []PersonalEntry { return personalEntries(store.snapshot(), "") }
func (store *Store) SharedKnowledge(project string) []PersonalEntry {
	if project == "" {
		return nil
	}
	return personalEntries(store.snapshot(), project)
}
func personalEntries(config Object, project string) []PersonalEntry {
	var entries []PersonalEntry
	for _, raw := range list(config["personalKnowledge"]) {
		row := object(raw)
		recipients := object(row["recipients"])
		if project != "" && recipients[project] != true {
			continue
		}
		entry := PersonalEntry{Body: text(row["body"])}
		if project == "" {
			rev, _ := number(row["revision"])
			at, _ := number(row["updatedAt"])
			entry.ID = text(row["id"])
			entry.Revision = int64(rev)
			entry.UpdatedAt = int64(at)
			for id, allowed := range recipients {
				if allowed == true {
					entry.Recipients = append(entry.Recipients, id)
				}
			}
			slices.Sort(entry.Recipients)
		}
		entries = append(entries, entry)
	}
	return entries
}
func (store *Store) ChangePersonalKnowledge(action, id, body, recipient string, revision int64, enabled bool) error {
	return store.update(func(config Object) error {
		rows := list(config["personalKnowledge"])
		instructions := text(config["instructions"])
		if action == "convert" {
			lines := strings.Split(instructions, "\n")
			for i, line := range lines {
				if id != "line:"+strconv.Itoa(i) || body != line || textutil.Trim(body) == "" {
					continue
				}
				// Store the original position including other converted rows. That
				// lets the user restore several rules in any order, even duplicates.
				var slots []int
				for _, raw := range rows {
					if at, ok := number(object(raw)["position"]); ok {
						slots = append(slots, int(at))
					}
				}
				slices.Sort(slots)
				position := i
				for _, at := range slots {
					if at <= position {
						position++
					}
				}
				config["instructions"] = strings.Join(slices.Delete(lines, i, i+1), "\n")
				item := Object{"id": "personal:" + uuid.NewString(), "body": body, "position": position, "lineCount": len(lines) + len(slots), "revision": 1, "updatedAt": time.Now().UnixMilli(), "recipients": Object{}}
				config["personalKnowledge"] = append([]any{item}, rows...)
				return nil
			}
			return domainerr.NotFound(id)
		}
		for i, raw := range rows {
			row := object(raw)
			rev, _ := number(row["revision"])
			if id == "" || text(row["id"]) != id || int64(rev) != revision {
				continue
			}
			switch action {
			case "share":
				if recipient == "" {
					return bad("recipient")
				}
				recipients := object(row["recipients"])
				if recipients == nil {
					recipients = Object{}
				}
				if enabled {
					recipients[recipient] = true
				} else {
					delete(recipients, recipient)
				}
				row["recipients"] = recipients
				row["revision"] = revision + 1
				return nil
			case "restore":
				line := text(row["body"])
				lines := strings.Split(instructions, "\n")
				// An empty string can mean no lines, or one remaining blank line.
				count, _ := number(row["lineCount"])
				if instructions == "" && int(count) <= len(rows) {
					lines = nil
				}
				at, positioned := number(row["position"])
				if positioned || !slices.Contains(lines, line) {
					index := len(lines)
					if positioned {
						index = int(at)
						for _, other := range rows {
							if slot, ok := number(object(other)["position"]); ok && slot < at {
								index--
							}
						}
					}
					next := strings.Join(slices.Insert(lines, min(len(lines), max(0, index)), line), "\n")
					if length(next) > 16000 {
						return domainerr.New("error.instructionsFull", nil)
					}
					config["instructions"] = next
				}
			case "forget":
				if at, ok := number(row["position"]); ok {
					for _, other := range rows {
						if count, ok := number(object(other)["lineCount"]); ok {
							object(other)["lineCount"] = count - 1
						}
						if slot, ok := number(object(other)["position"]); ok && slot > at {
							object(other)["position"] = slot - 1
						}
					}
				}
			default:
				return bad("knowledge action")
			}
			config["personalKnowledge"] = slices.Delete(rows, i, i+1)
			return nil
		}
		return domainerr.NotFound(id)
	})
}
