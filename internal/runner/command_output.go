package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/daidr/Ariadne/sdk"
	"github.com/dlclark/regexp2/v2"
	"golang.org/x/text/encoding/unicode"
)

const (
	toolOutputSourceName         = "tool-output"
	toolOutputDirName            = "tool-output"
	toolOutputMaxAge             = 7 * 24 * time.Hour
	toolOutputPruneInterval      = time.Hour
	defaultToolOutputLimit       = 30_000
	maxSavedToolOutputBytes      = 4 << 20   // 4 MiB
	toolOutputSearchMaxLineUnits = 2000      // aligned with readFileMaxLineUnits
	toolOutputSearchMaxBytes     = 50 * 1024 // 50 KiB (aligned with readFileMaxBytes)
)

var (
	lastToolOutputPrune    atomic.Int64
	safeToolOutputPrefixes = []string{"cmd-", "mcp-", "browser-", "tool-"}
)

func safeToolOutputSegment(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

func isSafeToolOutputFile(name string) bool {
	if len(name) > 128 || !strings.HasSuffix(name, ".txt") {
		return false
	}
	prefixOK := false
	for _, prefix := range safeToolOutputPrefixes {
		if strings.HasPrefix(name, prefix) && len(name) > len(prefix)+len(".txt") {
			prefixOK = true
			break
		}
	}
	if !prefixOK {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return !strings.Contains(name, "..")
}

func (turn *turn) toolOutputDir() (string, error) {
	if turn == nil || turn.Runner == nil || strings.TrimSpace(turn.Home) == "" {
		return "", errors.New("tool output storage is unavailable")
	}
	if !safeToolOutputSegment(turn.conversation.ID) {
		return "", errors.New("conversation ID cannot store tool output")
	}
	return filepath.Join(turn.Home, toolOutputDirName, turn.conversation.ID), nil
}

func (turn *turn) canStoreToolOutput() bool {
	_, err := turn.toolOutputDir()
	return err == nil
}

func (turn *turn) toolOutputLimit() int {
	limit := defaultToolOutputLimit
	if turn != nil && turn.Runner != nil && turn.Settings != nil {
		config := turn.Settings.TurnSettings(turn.conversation.ProjectID)
		if limits, ok := config["limits"].(map[string]any); ok {
			if configured := int(asNumber(limits["commandOutput"])); configured > 0 {
				limit = configured
			}
		}
	}
	return min(max(2000, limit), maxToolResultChars-512)
}

func (turn *turn) toolOutputView() (sdk.SourceView, error) {
	dir, err := turn.toolOutputDir()
	if err != nil {
		return nil, err
	}
	return &toolOutputView{dir: dir, convID: turn.conversation.ID}, nil
}

func (turn *turn) saveToolOutput(prefix, content string) string {
	dir, err := turn.toolOutputDir()
	if err != nil {
		return ""
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return ""
	}
	cleanPrefix := "tool"
	switch prefix {
	case "cmd", "mcp", "browser", "tool":
		cleanPrefix = prefix
	}
	payload := capSavedToolOutput(content, maxSavedToolOutputBytes)
	var suffix [4]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return ""
	}
	name := fmt.Sprintf("%s-%d-%s.txt", cleanPrefix, time.Now().UnixMilli(), hex.EncodeToString(suffix[:]))
	target := filepath.Join(dir, name)
	file, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return ""
	}
	_, writeErr := io.WriteString(file, payload)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		_ = os.Remove(target)
		return ""
	}
	maybePruneToolOutputs(filepath.Join(turn.Home, toolOutputDirName), time.Now())
	return name
}

func (turn *turn) saveCommandOutput(result sdk.ExecResult) string {
	var full strings.Builder
	fmt.Fprintf(&full, "Exit code %d\n", result.ExitCode)
	if result.Stdout != "" {
		full.WriteString("--- stdout ---\n")
		full.WriteString(result.Stdout)
		if !strings.HasSuffix(result.Stdout, "\n") {
			full.WriteByte('\n')
		}
	}
	if result.Stderr != "" {
		full.WriteString("--- stderr ---\n")
		full.WriteString(result.Stderr)
		if !strings.HasSuffix(result.Stderr, "\n") {
			full.WriteByte('\n')
		}
	}
	return turn.saveToolOutput("cmd", full.String())
}

func toolOutputTruncationFooter(totalLines, totalBytes int, savedName string) string {
	if savedName != "" {
		return fmt.Sprintf("\n[Output truncated: total %d lines, %d bytes. Full output saved: use read_file(source=%q, path=%q, offset=1) or search(source=%q, path=%q, pattern=\"...\").]",
			totalLines, totalBytes, toolOutputSourceName, savedName, toolOutputSourceName, savedName)
	}
	return fmt.Sprintf("\n[Output truncated: total %d lines, %d bytes.]", totalLines, totalBytes)
}

type formattedToolOutput struct {
	excerpt   string
	footer    string
	savedName string
	truncated bool
}

func (turn *turn) formatToolTextOutput(prefix, content string, limit int) formattedToolOutput {
	if limit <= 0 || outputUnits(content) <= limit {
		return formattedToolOutput{excerpt: content}
	}
	savedName := turn.saveToolOutput(prefix, content)
	return formatTextOutputWithSaved(content, limit, savedName)
}

func formatTextOutputWithSaved(content string, limit int, savedName string) formattedToolOutput {
	if limit <= 0 || outputUnits(content) <= limit {
		return formattedToolOutput{excerpt: content}
	}
	totalLines := countOutputLines(content)
	totalBytes := len(content)
	footer := toolOutputTruncationFooter(totalLines, totalBytes, savedName)
	if outputUnits(footer) > limit/2 {
		footer = ""
	}
	budget := max(0, limit-outputUnits(footer))
	excerpt, cut := commandExcerptWithStatus(content, budget)
	if !cut {
		return formattedToolOutput{excerpt: content}
	}
	return formattedToolOutput{
		excerpt:   excerpt,
		footer:    footer,
		savedName: savedName,
		truncated: true,
	}
}

func capSavedToolOutput(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	const marker = "\n[… saved output capped at 4 MiB …]\n"
	if limit <= len(marker) {
		return trimUTF8Head(text, limit)
	}
	budget := limit - len(marker)
	head := trimUTF8Head(text, budget/2)
	tail := trimUTF8Tail(text, budget-len(head))
	return head + marker + tail
}

func trimUTF8Head(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	i := maxBytes
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}

func trimUTF8Tail(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	i := len(s) - maxBytes
	for i < len(s) && !utf8.RuneStart(s[i]) {
		i++
	}
	return s[i:]
}

func maybePruneToolOutputs(root string, now time.Time) {
	nowUnix := now.UnixNano()
	prev := lastToolOutputPrune.Load()
	if prev != 0 && time.Duration(nowUnix-prev) < toolOutputPruneInterval {
		return
	}
	if !lastToolOutputPrune.CompareAndSwap(prev, nowUnix) {
		return
	}
	pruneToolOutputDir(root, now, toolOutputMaxAge)
}

func pruneToolOutputDir(root string, now time.Time, maxAge time.Duration) {
	convEntries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, conv := range convEntries {
		if conv.Type()&os.ModeSymlink != 0 || !conv.IsDir() || !safeToolOutputSegment(conv.Name()) {
			continue
		}
		convDir := filepath.Join(root, conv.Name())
		files, err := os.ReadDir(convDir)
		if err != nil {
			continue
		}
		remaining := 0
		for _, entry := range files {
			if entry.Type()&os.ModeSymlink != 0 || !entry.Type().IsRegular() || !isSafeToolOutputFile(entry.Name()) {
				remaining++
				continue
			}
			info, err := entry.Info()
			if err != nil {
				remaining++
				continue
			}
			if now.Sub(info.ModTime()) > maxAge {
				_ = os.Remove(filepath.Join(convDir, entry.Name()))
				continue
			}
			remaining++
		}
		if remaining == 0 {
			_ = os.Remove(convDir)
		}
	}
}

type toolOutputView struct {
	dir    string
	convID string
}

func (v *toolOutputView) Ref() string {
	return toolOutputSourceName + ":" + v.convID
}

func (v *toolOutputView) checkDir() error {
	info, err := os.Lstat(v.dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return &sdk.WorkspacePathError{Path: toolOutputSourceName, Reason: "is unavailable"}
	}
	return nil
}

func (v *toolOutputView) resolveFile(path string) (string, string, os.FileInfo, error) {
	cleaned := strings.TrimSpace(path)
	if !isSafeToolOutputFile(cleaned) {
		return "", "", nil, &sdk.WorkspacePathError{Path: path, Reason: "is outside saved tool outputs"}
	}
	if err := v.checkDir(); err != nil {
		if os.IsNotExist(err) {
			return "", "", nil, fmt.Errorf("saved tool output %q not found", cleaned)
		}
		return "", "", nil, err
	}
	full := filepath.Join(v.dir, cleaned)
	if filepath.Dir(full) != v.dir {
		return "", "", nil, &sdk.WorkspacePathError{Path: path, Reason: "is outside saved tool outputs"}
	}
	info, err := os.Lstat(full)
	if err != nil {
		return "", "", nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", "", nil, &sdk.WorkspacePathError{Path: path, Reason: "is not a regular tool output file"}
	}
	return full, cleaned, info, nil
}

func (v *toolOutputView) ReadBytes(_ context.Context, path string, maxBytes int64) ([]byte, error) {
	full, name, info, err := v.resolveFile(path)
	if err != nil {
		return nil, err
	}
	if maxBytes > 0 && info.Size() > maxBytes {
		return nil, &sdk.FileTooLargeError{Path: name, Size: info.Size(), Max: maxBytes}
	}
	file, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if maxBytes <= 0 {
		return io.ReadAll(file)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, &sdk.FileTooLargeError{Path: name, Size: int64(len(data)), Max: maxBytes}
	}
	return data, nil
}

func (v *toolOutputView) listNames() ([]string, error) {
	if err := v.checkDir(); err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, err
	}
	entries, err := os.ReadDir(v.dir)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 || !entry.Type().IsRegular() || !isSafeToolOutputFile(entry.Name()) {
			continue
		}
		names = append(names, entry.Name())
	}
	slices.Sort(names)
	return names, nil
}

func (v *toolOutputView) List(_ context.Context, path string) ([]sdk.DirectoryEntry, error) {
	cleaned := strings.TrimSpace(path)
	if cleaned != "" && cleaned != "." && cleaned != "./" {
		return nil, &sdk.WorkspacePathError{Path: path, Reason: "is outside saved tool outputs"}
	}
	names, err := v.listNames()
	if err != nil {
		return nil, err
	}
	entries := make([]sdk.DirectoryEntry, 0, len(names))
	for _, name := range names {
		entries = append(entries, sdk.DirectoryEntry{Name: name, Kind: "file"})
	}
	return entries, nil
}

func (v *toolOutputView) Files(_ context.Context, path string) (sdk.FileListing, error) {
	cleaned := strings.TrimSpace(path)
	if cleaned == "" || cleaned == "." || cleaned == "./" {
		names, err := v.listNames()
		if err != nil {
			return sdk.FileListing{}, err
		}
		return sdk.FileListing{Files: names}, nil
	}
	_, name, _, err := v.resolveFile(cleaned)
	if err != nil {
		return sdk.FileListing{}, err
	}
	return sdk.FileListing{Files: []string{name}}, nil
}

func (v *toolOutputView) Search(ctx context.Context, pattern, path string, options sdk.SearchOptions) (sdk.FileSearchResult, error) {
	empty := sdk.FileSearchResult{Lines: []string{}}
	if len(pattern) > 64<<10 {
		empty.Error = new("search pattern exceeds 64 KiB")
		return empty, nil
	}
	flags := regexp2.ECMAScript
	if options.IgnoreCase {
		flags |= regexp2.IgnoreCase
	}
	match, err := regexp2.Compile(pattern, flags)
	if err != nil {
		empty.Error = new(err.Error())
		return empty, nil
	}
	match.MatchTimeout = 100 * time.Millisecond
	keep, err := sdk.SearchFilter(options.Glob)
	if err != nil {
		return empty, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	listed, err := v.Files(ctx, path)
	if err != nil {
		return empty, err
	}
	lines := []string{}
	totalBytes := 0
	more := false
	budgetReached := false
	for _, file := range listed.Files {
		if err := ctx.Err(); err != nil {
			return empty, err
		}
		if budgetReached || len(lines) >= sdk.MaxMatchLines {
			more = true
			break
		}
		if !keep(file + ":") {
			continue
		}
		data, err := v.ReadBytes(ctx, file, maxSavedToolOutputBytes)
		if err != nil || bytes.IndexByte(data, 0) >= 0 {
			continue
		}
		data, err = unicode.UTF8BOM.NewDecoder().Bytes(data)
		if err != nil {
			continue
		}
		inFile := 0
		for i, line := range strings.Split(string(data), "\n") {
			if err := ctx.Err(); err != nil {
				return empty, err
			}
			cleanLine := strings.TrimSuffix(line, "\r")
			runes := []rune(cleanLine)
			found, err := match.FindRunesMatch(runes)
			if err != nil {
				empty.Error = new(fmt.Sprintf("search expression failed: %s", err))
				return empty, nil
			}
			if found == nil {
				continue
			}
			if inFile >= sdk.MaxFileMatches || len(lines) >= sdk.MaxMatchLines {
				more = true
				break
			}
			excerpt := clipToolOutputSearchLine(runes, found.RuneIndex, found.RuneLength, toolOutputSearchMaxLineUnits)
			entry := file + ":" + strconv.Itoa(i+1) + ":" + excerpt
			added := len(entry)
			if len(lines) > 0 {
				added++
			}
			if len(lines) > 0 && totalBytes+added > toolOutputSearchMaxBytes {
				more = true
				budgetReached = true
				break
			}
			lines = append(lines, entry)
			totalBytes += added
			inFile++
		}
	}
	return sdk.FileSearchResult{Lines: lines, More: more}, nil
}

func runeUTF16Units(r rune) int {
	if r > 0xffff {
		return 2
	}
	return 1
}

func clipToolOutputSearchLine(runes []rune, matchStart, matchLen, maxUnits int) string {
	totalUnits := 0
	for _, r := range runes {
		totalUnits += runeUTF16Units(r)
	}
	if maxUnits <= 0 || totalUnits <= maxUnits {
		return string(runes)
	}

	start := max(0, min(matchStart, len(runes)))
	end := max(start, min(start+max(0, matchLen), len(runes)))
	matchUnits := 0
	for i := start; i < end; i++ {
		matchUnits += runeUTF16Units(runes[i])
	}

	// Reserve up to 2 UTF-16 units for leading and trailing ellipsis markers.
	contentBudget := max(1, maxUnits-2)
	if matchUnits > contentBudget {
		end = start
		used := 0
		for end < len(runes) {
			u := runeUTF16Units(runes[end])
			if used+u > contentBudget && end > start {
				break
			}
			used += u
			end++
		}
	} else {
		extra := contentBudget - matchUnits
		leftBudget := extra / 2
		rightBudget := extra - leftBudget
		leftUsed := 0
		for start > 0 {
			u := runeUTF16Units(runes[start-1])
			if leftUsed+u > leftBudget {
				break
			}
			leftUsed += u
			start--
		}
		rightUsed := 0
		for end < len(runes) {
			u := runeUTF16Units(runes[end])
			if rightUsed+u > rightBudget {
				break
			}
			rightUsed += u
			end++
		}
		used := matchUnits + leftUsed + rightUsed
		for start > 0 {
			u := runeUTF16Units(runes[start-1])
			if used+u > contentBudget {
				break
			}
			used += u
			start--
		}
		for end < len(runes) {
			u := runeUTF16Units(runes[end])
			if used+u > contentBudget {
				break
			}
			used += u
			end++
		}
	}

	var out strings.Builder
	if start > 0 {
		out.WriteString("…")
	}
	out.WriteString(string(runes[start:end]))
	if end < len(runes) {
		out.WriteString("…")
	}
	return out.String()
}
