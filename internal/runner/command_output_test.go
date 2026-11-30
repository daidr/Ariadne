package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/daidr/Ariadne/internal/background"
	"github.com/daidr/Ariadne/internal/core"
	"github.com/daidr/Ariadne/sdk"
)

func TestTruncatedCommandOutputPersistedAndReadableViaControlledSource(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	threadA := &turn{
		Runner:       &Runner{Home: home},
		conversation: core.ConversationView{ID: "thr_alpha", ProjectID: "prj_1", Role: "thread"},
	}
	threadB := &turn{
		Runner:       &Runner{Home: home},
		conversation: core.ConversationView{ID: "thr_beta", ProjectID: "prj_1", Role: "thread"},
	}

	var stdout strings.Builder
	stdout.WriteString("HEADER_START\n")
	for i := 1; i <= 400; i++ {
		if i == 200 {
			stdout.WriteString("MIDDLE_NEEDLE_MARKER_42\n")
		} else {
			stdout.WriteString("repetitive verbose log line padding payload 0123456789\n")
		}
	}
	stdout.WriteString("FOOTER_END\n")

	out, err := threadA.formatCommandResult(background.Execution{Result: sdk.ExecResult{
		ExitCode: 0,
		Stdout:   stdout.String(),
		Stderr:   "stderr diagnostic line\n",
	}}, 2000, "")
	if err != nil {
		t.Fatalf("formatCommandResult failed: %v", err)
	}
	if len(out) > 2020 {
		t.Fatalf("formatted output exceeded budget: %d bytes", len(out))
	}
	if strings.Contains(out, "MIDDLE_NEEDLE_MARKER_42") {
		t.Fatalf("expected middle marker to be omitted from truncated excerpt")
	}
	for _, want := range []string{"HEADER_START", "FOOTER_END", "output truncated:", "Full output saved:", `source="tool-output"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("formatted output missing %q:\n%s", want, out)
		}
	}

	re := regexp.MustCompile(`path="(cmd-[^"]+\.txt)"`)
	m := re.FindStringSubmatch(out)
	if len(m) != 2 {
		t.Fatalf("could not extract saved filename from output:\n%s", out)
	}
	savedName := m[1]

	// Verify file exists in session data dir and is NOT in cwd.
	savedFull := filepath.Join(home, toolOutputDirName, "thr_alpha", savedName)
	if _, err := os.Stat(savedFull); err != nil {
		t.Fatalf("saved output file missing at %s: %v", savedFull, err)
	}

	// Verify read_file reads saved output cleanly via source="tool-output".
	content, _, err := threadA.readFile(ctx, args{"source": toolOutputSourceName, "path": savedName, "offset": float64(1), "limit": float64(500)})
	if err != nil {
		t.Fatalf("read_file(source=tool-output) failed: %v", err)
	}
	if !strings.Contains(content, "MIDDLE_NEEDLE_MARKER_42") || !strings.Contains(content, "stderr diagnostic line") {
		t.Fatalf("read_file missed expected full output content:\n%s", content)
	}

	// Verify search finds truncated middle lines via source="tool-output".
	found, err := threadA.searchFiles(ctx, args{"source": toolOutputSourceName, "path": savedName, "pattern": "MIDDLE_NEEDLE_MARKER_42"})
	if err != nil {
		t.Fatalf("search(source=tool-output) failed: %v", err)
	}
	if !strings.Contains(found, savedName+":") || !strings.Contains(found, "MIDDLE_NEEDLE_MARKER_42") {
		t.Fatalf("unexpected search result: %q", found)
	}

	// Verify list_dir and find_files work on source="tool-output".
	listed, err := threadA.listDirectory(ctx, args{"source": toolOutputSourceName})
	if err != nil || !strings.Contains(listed, savedName) {
		t.Fatalf("list_dir(source=tool-output) = %q, %v", listed, err)
	}
	foundFiles, err := threadA.findFiles(ctx, args{"source": toolOutputSourceName, "pattern": "cmd-*.txt"})
	if err != nil || !strings.Contains(foundFiles, savedName) {
		t.Fatalf("find_files(source=tool-output) = %q, %v", foundFiles, err)
	}

	// Cross-conversation isolation: threadB cannot read or search threadA's saved output.
	if _, _, err := threadB.readFile(ctx, args{"source": toolOutputSourceName, "path": savedName}); err == nil {
		t.Fatal("threadB was able to read threadA's saved tool output")
	}

	// Path traversal & invalid filenames must be rejected.
	for _, badPath := range []string{"../thr_alpha/" + savedName, "..\\thr_alpha\\" + savedName, "/etc/passwd", `C:\Windows\win.ini`, "secret.txt", "sub/cmd-1.txt"} {
		if _, _, err := threadA.readFile(ctx, args{"source": toolOutputSourceName, "path": badPath}); err == nil {
			t.Fatalf("accepted unsafe tool-output path %q", badPath)
		}
		if _, err := threadA.searchFiles(ctx, args{"source": toolOutputSourceName, "path": badPath, "pattern": "HEADER"}); err == nil {
			t.Fatalf("search accepted unsafe tool-output path %q", badPath)
		}
	}

	// Outputs larger than 1 MiB (e.g. 1.2 MiB) are still readable and searchable via source="tool-output".
	bigBody := strings.Repeat("0123456789abcdef\n", 75_000) + "LARGE_OUTPUT_TAIL_MARKER\n"
	bigOut, err := threadA.formatCommandResult(background.Execution{Result: sdk.ExecResult{ExitCode: 0, Stdout: bigBody}}, 3000, "")
	if err != nil {
		t.Fatalf("large formatCommandResult failed: %v", err)
	}
	bigMatch := re.FindStringSubmatch(bigOut)
	if len(bigMatch) != 2 {
		t.Fatalf("missing saved filename for large output:\n%s", bigOut)
	}
	bigRead, _, err := threadA.readFile(ctx, args{"source": toolOutputSourceName, "path": bigMatch[1], "offset": float64(1), "limit": float64(5)})
	if err != nil || !strings.Contains(bigRead, "0123456789abcdef") {
		t.Fatalf("read_file on >1MiB saved output failed: %q, %v", bigRead, err)
	}
	bigSearch, err := threadA.searchFiles(ctx, args{"source": toolOutputSourceName, "path": bigMatch[1], "pattern": "LARGE_OUTPUT_TAIL_MARKER"})
	if err != nil || !strings.Contains(bigSearch, "LARGE_OUTPUT_TAIL_MARKER") {
		t.Fatalf("search on >1MiB saved output failed: %q, %v", bigSearch, err)
	}
}

func TestPruneToolOutputDirRemovesExpiredFilesAndEmptyDirs(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), toolOutputDirName)
	oldDir := filepath.Join(root, "thr_old")
	mixedDir := filepath.Join(root, "thr_mixed")
	if err := os.MkdirAll(oldDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(mixedDir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	expired := now.Add(-8 * 24 * time.Hour)
	fresh := now.Add(-2 * time.Hour)

	oldOnly := filepath.Join(oldDir, "cmd-100-aaaa1111.txt")
	mixedOld := filepath.Join(mixedDir, "cmd-200-bbbb2222.txt")
	mixedFresh := filepath.Join(mixedDir, "cmd-300-cccc3333.txt")
	for _, p := range []string{oldOnly, mixedOld, mixedFresh} {
		if err := os.WriteFile(p, []byte("log\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(oldOnly, expired, expired); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(mixedOld, expired, expired); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(mixedFresh, fresh, fresh); err != nil {
		t.Fatal(err)
	}

	pruneToolOutputDir(root, now, toolOutputMaxAge)

	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("expected empty expired dir to be removed, stat err = %v", err)
	}
	if _, err := os.Stat(mixedOld); !os.IsNotExist(err) {
		t.Fatalf("expected expired file in mixed dir to be removed, stat err = %v", err)
	}
	if _, err := os.Stat(mixedFresh); err != nil {
		t.Fatalf("expected fresh file to remain, stat err = %v", err)
	}
}

func TestCommandOutputMultibyteUTF16Consistency(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	t.Run("multibyte output within UTF-16 limit is not persisted or marked truncated", func(t *testing.T) {
		home := t.TempDir()
		active := &turn{
			Runner:       &Runner{Home: home},
			conversation: core.ConversationView{ID: "thr_cjk_fit", ProjectID: "prj_1", Role: "thread"},
		}
		// 500 Chinese chars = 1,500 UTF-8 bytes (> limit 1000) but only 500 UTF-16 units (<= limit 1000).
		cjk := strings.Repeat("中文日志测试输出行\n", 50)
		if len(cjk) <= 1000 || outputUnits(cjk) >= 1000 {
			t.Fatalf("bad test fixture: bytes=%d units=%d", len(cjk), outputUnits(cjk))
		}
		out, err := active.formatCommandResult(background.Execution{Result: sdk.ExecResult{
			ExitCode: 0,
			Stdout:   cjk,
		}}, 1000, "")
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if strings.Contains(out, "[Output truncated:") || strings.Contains(out, "output truncated") {
			t.Fatalf("unexpected truncation notice for output within UTF-16 unit limit: %q", out)
		}
		if !strings.Contains(out, cjk) {
			t.Fatalf("expected full Chinese output to be preserved")
		}
		dir := filepath.Join(home, toolOutputDirName, "thr_cjk_fit")
		if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
			t.Fatalf("expected no persisted tool-output file when output was not truncated, stat err = %v", statErr)
		}
	})

	t.Run("multibyte output exceeding UTF-16 limit is truncated, persisted, and readable", func(t *testing.T) {
		home := t.TempDir()
		active := &turn{
			Runner:       &Runner{Home: home},
			conversation: core.ConversationView{ID: "thr_cjk_cut", ProjectID: "prj_1", Role: "thread"},
		}
		// 1,600 Chinese units (> limit 1000) with a unique middle marker.
		var sb strings.Builder
		sb.WriteString("开头标记\n")
		for i := 0; i < 80; i++ {
			if i == 40 {
				sb.WriteString("中间定位关键字_9527\n")
			} else {
				sb.WriteString("这是一段包含中文字符的详细构建日志内容\n")
			}
		}
		sb.WriteString("结尾标记\n")
		cjk := sb.String()
		if outputUnits(cjk) <= 1000 {
			t.Fatalf("bad test fixture: units=%d", outputUnits(cjk))
		}
		out, err := active.formatCommandResult(background.Execution{Result: sdk.ExecResult{
			ExitCode: 0,
			Stdout:   cjk,
		}}, 1000, "")
		if err != nil {
			t.Fatalf("unexpected err: %v", err)
		}
		if !strings.Contains(out, "output truncated:") || !strings.Contains(out, "[Output truncated:") {
			t.Fatalf("expected truncation notices for oversized Chinese output, got: %q", out)
		}
		if strings.Contains(out, "中间定位关键字_9527") {
			t.Fatalf("expected middle Chinese line to be omitted from truncated excerpt")
		}
		// Total output excluding the "Exit code 0\n" prefix stays within the 1000-unit budget.
		body := strings.TrimPrefix(out, "Exit code 0\n")
		if gotUnits := outputUnits(body); gotUnits > 1000 {
			t.Fatalf("truncated Chinese output exceeded 1000 UTF-16 units: got %d", gotUnits)
		}
		match := regexp.MustCompile(`path="(cmd-[^"]+\.txt)"`).FindStringSubmatch(out)
		if len(match) != 2 {
			t.Fatalf("missing saved file path in footer: %q", out)
		}
		hits, err := active.searchFiles(ctx, args{"source": toolOutputSourceName, "path": match[1], "pattern": "中间定位关键字_9527"})
		if err != nil || !strings.Contains(hits, "中间定位关键字_9527") {
			t.Fatalf("search on saved Chinese output failed: hits=%q err=%v", hits, err)
		}
	})
}

func TestSafeToolOutputFilePrefixesAndPruneAllKinds(t *testing.T) {
	t.Parallel()
	for _, valid := range []string{"cmd-1-abcd1234.txt", "mcp-1-abcd1234.txt", "browser-1-abcd1234.txt", "tool-1-abcd1234.txt", "mcp-a.txt"} {
		if !isSafeToolOutputFile(valid) {
			t.Fatalf("expected %q to be accepted as safe tool-output filename", valid)
		}
	}
	for _, invalid := range []string{
		"", "cmd-.txt", "mcp-.txt", "browser-.txt", "tool-.txt",
		"secret.txt", "mcp-1.png", "../mcp-1.txt", "sub/mcp-1.txt", "mcp-..txt",
		"browser-1.txt/evil", "cmd-1\n.txt", strings.Repeat("a", 130) + ".txt",
	} {
		if isSafeToolOutputFile(invalid) {
			t.Fatalf("expected %q to be rejected as unsafe tool-output filename", invalid)
		}
	}

	root := filepath.Join(t.TempDir(), toolOutputDirName)
	convDir := filepath.Join(root, "thr_all_kinds")
	if err := os.MkdirAll(convDir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	expired := now.Add(-(toolOutputMaxAge + time.Hour))
	fresh := now.Add(-time.Hour)

	expiredFiles := []string{
		filepath.Join(convDir, "cmd-old-11111111.txt"),
		filepath.Join(convDir, "mcp-old-22222222.txt"),
		filepath.Join(convDir, "browser-old-33333333.txt"),
		filepath.Join(convDir, "tool-old-44444444.txt"),
	}
	freshFile := filepath.Join(convDir, "mcp-fresh-55555555.txt")
	unmanagedFile := filepath.Join(convDir, "keep-me.txt")

	for _, p := range append(append([]string{}, expiredFiles...), freshFile, unmanagedFile) {
		if err := os.WriteFile(p, []byte("payload\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range append(append([]string{}, expiredFiles...), unmanagedFile) {
		if err := os.Chtimes(p, expired, expired); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(freshFile, fresh, fresh); err != nil {
		t.Fatal(err)
	}

	pruneToolOutputDir(root, now, toolOutputMaxAge)

	for _, p := range expiredFiles {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected expired file %s to be pruned, stat err = %v", p, err)
		}
	}
	for _, p := range []string{freshFile, unmanagedFile} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected %s to remain, stat err = %v", p, err)
		}
	}
}

func TestFormatToolTextOutputThresholdBoundaryAndCap(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	active := &turn{
		Runner:       &Runner{Home: home},
		conversation: core.ConversationView{ID: "thr_boundary", ProjectID: "prj_1", Role: "thread"},
	}

	// Exact limit (2000 UTF-16 units) must not truncate or persist.
	exact := strings.Repeat("a", 2000)
	gotExact := active.formatToolTextOutput("tool", exact, 2000)
	if gotExact.truncated || gotExact.savedName != "" || gotExact.footer != "" || gotExact.excerpt != exact {
		t.Fatalf("expected exact-limit output not to truncate: %+v", gotExact)
	}
	dir := filepath.Join(home, toolOutputDirName, "thr_boundary")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("expected no tool-output dir at exact limit, stat err = %v", err)
	}

	// One UTF-16 unit over limit must truncate and persist.
	over := strings.Repeat("a", 2001)
	gotOver := active.formatToolTextOutput("tool", over, 2000)
	if !gotOver.truncated || gotOver.savedName == "" || !strings.HasPrefix(gotOver.savedName, "tool-") {
		t.Fatalf("expected over-limit output to truncate and persist: %+v", gotOver)
	}
	if gotUnits := outputUnits(gotOver.excerpt) + outputUnits(gotOver.footer); gotUnits > 2000 {
		t.Fatalf("truncated output exceeded 2000 UTF-16 units: got %d", gotUnits)
	}
	if !strings.Contains(gotOver.excerpt, "bytes omitted") || strings.Contains(gotOver.excerpt, "0 lines /") {
		t.Fatalf("unexpected single-line truncation notice: %q", gotOver.excerpt)
	}

	// Oversized payload (> 4 MiB) is capped on disk while remaining readable via source="tool-output".
	huge := "HUGE_HEAD\n" + strings.Repeat("0123456789abcdef\n", 300_000) + "HUGE_TAIL\n"
	if len(huge) <= maxSavedToolOutputBytes {
		t.Fatalf("bad test fixture size: %d", len(huge))
	}
	gotHuge := active.formatToolTextOutput("mcp", huge, 2000)
	if !gotHuge.truncated || gotHuge.savedName == "" {
		t.Fatalf("expected huge output to persist: %+v", gotHuge)
	}
	savedPath := filepath.Join(dir, gotHuge.savedName)
	info, err := os.Stat(savedPath)
	if err != nil {
		t.Fatalf("stat huge saved output: %v", err)
	}
	if info.Size() > maxSavedToolOutputBytes {
		t.Fatalf("saved output exceeded 4 MiB cap: %d", info.Size())
	}
	tailHit, err := active.searchFiles(ctx, args{"source": toolOutputSourceName, "path": gotHuge.savedName, "pattern": "HUGE_TAIL"})
	if err != nil || !strings.Contains(tailHit, "HUGE_TAIL") {
		t.Fatalf("search for tail marker on capped output failed: %q, %v", tailHit, err)
	}
}

func TestToolOutputSearchClipsLongSingleLineAndCapsTotalBytes(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	home := t.TempDir()
	active := &turn{
		Runner:       &Runner{Home: home},
		conversation: core.ConversationView{ID: "thr_search_cap", ProjectID: "prj_1", Role: "thread"},
	}

	t.Run("single-line >250 KiB JSON match past 200 KiB returns bounded context window", func(t *testing.T) {
		prefixChunk := `{"idx":"pad","payload":"0123456789abcdefghijklmnopqrstuvwxyz0123456789"},`
		prefix := `{"head":"START_MARKER_001","items":[` + strings.Repeat(prefixChunk, 3200) // ~227 KiB (> 200 KiB)
		if len(prefix) <= 210<<10 {
			t.Fatalf("bad fixture: expected prefix > 210 KiB, got %d", len(prefix))
		}
		needle := `{"target":"NEEDLE_AFTER_200K_9981","status":"found"}`
		suffix := `,` + strings.Repeat(prefixChunk, 700) + `],"tail":"END_MARKER_999"}`
		bigJSON := prefix + needle + suffix
		if len(bigJSON) <= 250<<10 {
			t.Fatalf("bad fixture: expected > 250 KiB single-line JSON, got %d", len(bigJSON))
		}

		formatted := active.formatToolTextOutput("browser", bigJSON, defaultToolOutputLimit)
		if !formatted.truncated || formatted.savedName == "" {
			t.Fatalf("expected >250 KiB JSON to spill to tool-output: %+v", formatted)
		}

		hit, err := active.searchFiles(ctx, args{"source": toolOutputSourceName, "path": formatted.savedName, "pattern": "NEEDLE_AFTER_200K_9981"})
		if err != nil {
			t.Fatalf("searchFiles failed: %v", err)
		}
		if !strings.Contains(hit, "NEEDLE_AFTER_200K_9981") || !strings.Contains(hit, `"status":"found"`) {
			t.Fatalf("expected match past 200 KiB and surrounding context, got %q", hit)
		}
		prefixHeader := formatted.savedName + ":1:"
		if !strings.HasPrefix(hit, prefixHeader) {
			t.Fatalf("unexpected search prefix: %q", hit[:min(len(hit), 80)])
		}
		excerpt := strings.TrimPrefix(hit, prefixHeader)
		if !strings.HasPrefix(excerpt, "…") || !strings.HasSuffix(excerpt, "…") {
			t.Fatalf("expected ellipsis markers on both clipped ends, got prefix=%q suffix=%q", excerpt[:min(len(excerpt), 20)], excerpt[max(0, len(excerpt)-20):])
		}
		if units := outputUnits(excerpt); units > toolOutputSearchMaxLineUnits {
			t.Fatalf("clipped search line exceeded %d UTF-16 units: got %d", toolOutputSearchMaxLineUnits, units)
		}

		// Match near start should clip only the trailing end.
		headHit, err := active.searchFiles(ctx, args{"source": toolOutputSourceName, "path": formatted.savedName, "pattern": "START_MARKER_001"})
		if err != nil {
			t.Fatalf("head search failed: %v", err)
		}
		headExcerpt := strings.TrimPrefix(headHit, prefixHeader)
		if strings.HasPrefix(headExcerpt, "…") || !strings.HasSuffix(headExcerpt, "…") {
			t.Fatalf("expected only trailing ellipsis on head match, got start=%q end=%q", headExcerpt[:min(len(headExcerpt), 20)], headExcerpt[max(0, len(headExcerpt)-20):])
		}
		if units := outputUnits(headExcerpt); units > toolOutputSearchMaxLineUnits {
			t.Fatalf("head search excerpt exceeded %d UTF-16 units: got %d", toolOutputSearchMaxLineUnits, units)
		}

		// Match near end should clip only the leading end.
		tailHit, err := active.searchFiles(ctx, args{"source": toolOutputSourceName, "path": formatted.savedName, "pattern": "END_MARKER_999"})
		if err != nil {
			t.Fatalf("tail search failed: %v", err)
		}
		tailExcerpt := strings.TrimPrefix(tailHit, prefixHeader)
		if !strings.HasPrefix(tailExcerpt, "…") || strings.HasSuffix(tailExcerpt, "…") {
			t.Fatalf("expected only leading ellipsis on tail match, got start=%q end=%q", tailExcerpt[:min(len(tailExcerpt), 20)], tailExcerpt[max(0, len(tailExcerpt)-20):])
		}
		if units := outputUnits(tailExcerpt); units > toolOutputSearchMaxLineUnits {
			t.Fatalf("tail search excerpt exceeded %d UTF-16 units: got %d", toolOutputSearchMaxLineUnits, units)
		}

		// Broad regex matching the entire 250+ KiB line must still stay capped.
		broadHit, err := active.searchFiles(ctx, args{"source": toolOutputSourceName, "path": formatted.savedName, "pattern": `^\{.*\}$`})
		if err != nil {
			t.Fatalf("broad regex search failed: %v", err)
		}
		broadExcerpt := strings.TrimPrefix(broadHit, prefixHeader)
		if units := outputUnits(broadExcerpt); units > toolOutputSearchMaxLineUnits {
			t.Fatalf("broad match excerpt exceeded %d UTF-16 units: got %d", toolOutputSearchMaxLineUnits, units)
		}
	})

	t.Run("multibyte and surrogate-pair single-line match clips on valid UTF-8 and UTF-16 budget", func(t *testing.T) {
		unitLine := strings.Repeat("汉🚀", 1200) + "TARGET_EMOJI_命中" + strings.Repeat("字🎉", 1200)
		saved := active.saveToolOutput("mcp", unitLine)
		if saved == "" {
			t.Fatal("failed to save multibyte tool output")
		}
		hit, err := active.searchFiles(ctx, args{"source": toolOutputSourceName, "path": saved, "pattern": "TARGET_EMOJI_命中"})
		if err != nil {
			t.Fatalf("multibyte search failed: %v", err)
		}
		excerpt := strings.TrimPrefix(hit, saved+":1:")
		if !utf8.ValidString(excerpt) {
			t.Fatal("clipped multibyte search excerpt is not valid UTF-8")
		}
		if !strings.Contains(excerpt, "TARGET_EMOJI_命中") {
			t.Fatalf("clipped multibyte excerpt lost match: %q", excerpt)
		}
		if units := outputUnits(excerpt); units > toolOutputSearchMaxLineUnits {
			t.Fatalf("multibyte search excerpt exceeded %d UTF-16 units: got %d", toolOutputSearchMaxLineUnits, units)
		}
	})

	t.Run("cumulative output across many long matching lines stops at 50 KiB and sets More", func(t *testing.T) {
		var manyLines strings.Builder
		padding := strings.Repeat("x", 1500)
		for i := 0; i < 45; i++ {
			fmt.Fprintf(&manyLines, "MATCH_ROW_%03d %s\n", i, padding)
		}
		fileA := active.saveToolOutput("mcp", manyLines.String())
		fileB := active.saveToolOutput("browser", manyLines.String())
		if fileA == "" || fileB == "" {
			t.Fatal("failed to save multi-line tool output files")
		}

		// Single-file search (45 * ~1.5 KiB = ~68 KiB > 50 KiB cap, below MaxFileMatches=50).
		singleRes, err := active.searchFiles(ctx, args{"source": toolOutputSourceName, "path": fileA, "pattern": "MATCH_ROW_"})
		if err != nil {
			t.Fatalf("single-file capped search failed: %v", err)
		}
		const moreNotice = "\n[More matches exist. Narrow the search to see them.]"
		if !strings.HasSuffix(singleRes, moreNotice) {
			t.Fatalf("expected More notice when single-file search exceeds 50 KiB cap")
		}
		body := strings.TrimSuffix(singleRes, moreNotice)
		if len(body) > toolOutputSearchMaxBytes {
			t.Fatalf("single-file search body exceeded %d bytes cap: got %d", toolOutputSearchMaxBytes, len(body))
		}

		// Multi-file search across all saved files must also obey the 50 KiB cap.
		view, err := active.toolOutputView()
		if err != nil {
			t.Fatal(err)
		}
		searchView := view.(sdk.SourceSearch)
		rawRes, err := searchView.Search(ctx, "MATCH_ROW_", "", sdk.SearchOptions{})
		if err != nil {
			t.Fatalf("multi-file capped search failed: %v", err)
		}
		if !rawRes.More {
			t.Fatal("expected rawRes.More=true when cumulative matches exceed 50 KiB")
		}
		joined := strings.Join(rawRes.Lines, "\n")
		if len(joined) > toolOutputSearchMaxBytes {
			t.Fatalf("multi-file search exceeded %d bytes cap: got %d", toolOutputSearchMaxBytes, len(joined))
		}
	})
}
