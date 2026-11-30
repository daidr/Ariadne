package statusbar

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/daidr/Ariadne/sdk"
)

func isEnglishLocale(locale string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "en")
}

func ltext(en bool, zhCN, enUS string) string {
	if en {
		return enUS
	}
	return zhCN
}

func formatCompactNumber(n int64) string {
	if n < 0 {
		n = 0
	}
	switch {
	case n >= 1_000_000:
		v := float64(n) / 1_000_000
		if v >= 100 {
			return fmt.Sprintf("%.0fM", v)
		}
		return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") + "M"
	case n >= 1_000:
		v := float64(n) / 1_000
		if v >= 100 {
			return fmt.Sprintf("%.0fk", v)
		}
		return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") + "k"
	default:
		return strconv.FormatInt(n, 10)
	}
}

func formatDurationShort(ms int64, en bool) string {
	if ms < 0 {
		ms = 0
	}
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	if ms < 60_000 {
		return fmt.Sprintf("%.1fs", float64(ms)/1000)
	}
	minutes := ms / 60_000
	seconds := int64(math.Round(float64(ms%60_000) / 1000))
	if seconds == 60 {
		minutes++
		seconds = 0
	}
	if en {
		return fmt.Sprintf("%dm %ds", minutes, seconds)
	}
	return fmt.Sprintf("%d分%d秒", minutes, seconds)
}

func formatTPSValue(v float64) string {
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return "0.0"
	}
	if v >= 1000 {
		return fmt.Sprintf("%.0f", v)
	}
	return fmt.Sprintf("%.1f", v)
}

func currencySymbol(currency string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(currency)) {
	case "USD":
		return "$", true
	case "CNY", "RMB", "JPY":
		return "¥", true
	case "EUR":
		return "€", true
	case "GBP":
		return "£", true
	default:
		return strings.ToUpper(strings.TrimSpace(currency)), false
	}
}

func formatCost(currency string, amount float64) string {
	if amount < 0 || math.IsNaN(amount) || math.IsInf(amount, 0) {
		amount = 0
	}
	var num string
	switch {
	case amount > 0 && amount < 0.01:
		num = fmt.Sprintf("%.4f", amount)
	default:
		num = fmt.Sprintf("%.2f", amount)
	}
	sym, prefix := currencySymbol(currency)
	if prefix {
		return sym + num
	}
	if sym == "" {
		return num
	}
	return sym + " " + num
}

func orderedCurrencies(cost map[string]float64) []string {
	keys := make([]string, 0, len(cost))
	for cur, amount := range cost {
		if amount > 0 && !math.IsNaN(amount) && !math.IsInf(amount, 0) {
			keys = append(keys, cur)
		}
	}
	rank := func(c string) int {
		switch strings.ToUpper(c) {
		case "USD":
			return 0
		case "CNY", "RMB":
			return 1
		case "EUR":
			return 2
		default:
			return 3
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, rj := rank(keys[i]), rank(keys[j])
		if ri != rj {
			return ri < rj
		}
		return keys[i] < keys[j]
	})
	return keys
}

func truncateBranch(branch string, maxRunes int) string {
	clean := cleanSingleLine(branch, 256)
	runes := []rune(clean)
	if len(runes) <= maxRunes {
		return clean
	}
	// Preserve prefix and tail so feature branch identifiers stay recognizable.
	head := max(6, maxRunes/2-1)
	tail := max(6, maxRunes-head-1)
	if head+tail+1 > len(runes) {
		return clean
	}
	return string(runes[:head]) + "…" + string(runes[len(runes)-tail:])
}

func renderBuiltinItem(id string, ctx sdk.StatusBarContext, align string, locale string) *ItemView {
	en := isEnglishLocale(locale)
	align = sanitizeAlign(align, "left")

	switch id {
	case "builtin.ttft":
		m := ctx.Metrics
		if m == nil {
			return nil
		}
		if m.TTFTMs != nil {
			ms := *m.TTFTMs
			tone := "neutral"
			switch {
			case ms > 4000:
				tone = "danger"
			case ms >= 1500:
				tone = "warning"
			}
			val := formatDurationShort(ms, en)
			rows := []DetailRowView{
				{Label: ltext(en, "首字延迟", "Time to first token"), Value: val, Tone: tone},
			}
			if m.StepDurationMs != nil && *m.StepDurationMs > 0 {
				rows = append(rows, DetailRowView{
					Label: ltext(en, "本步耗时", "Step duration"),
					Value: formatDurationShort(*m.StepDurationMs, en),
				})
			}
			if m.TurnDurationMs != nil && *m.TurnDurationMs > 0 {
				rows = append(rows, DetailRowView{
					Label: ltext(en, "当前回合耗时", "Turn duration"),
					Value: formatDurationShort(*m.TurnDurationMs, en),
				})
			}
			if m.Steps > 0 {
				rows = append(rows, DetailRowView{
					Label: ltext(en, "已完成步数", "Steps"),
					Value: strconv.Itoa(m.Steps),
				})
			}
			return &ItemView{
				ID:         id,
				ProviderID: id,
				Text:       "TTFT " + val,
				Tone:       tone,
				Icon:       "bolt",
				Align:      align,
				Tooltip:    ltext(en, "首字延迟 "+val, "Time to first token "+val),
				Detail: &DetailView{
					Title: ltext(en, "首字延迟（TTFT）", "Time to First Token"),
					Rows:  rows,
				},
			}
		}
		if m.Streaming && m.WaitingFirstTokenMs != nil {
			wait := *m.WaitingFirstTokenMs
			text := "TTFT …"
			if wait >= 1000 {
				text = "TTFT " + formatDurationShort(wait, en) + "…"
			}
			return &ItemView{
				ID:         id,
				ProviderID: id,
				Text:       text,
				Tone:       "primary",
				Dot:        true,
				Icon:       "bolt",
				Align:      align,
				Streaming:  true,
				Tooltip:    ltext(en, "正在等待模型返回首字", "Waiting for first token"),
				Detail: &DetailView{
					Title: ltext(en, "首字延迟（TTFT）", "Time to First Token"),
					Rows: []DetailRowView{
						{Label: ltext(en, "状态", "Status"), Value: ltext(en, "等待首字中", "Waiting for first token"), Tone: "primary"},
						{Label: ltext(en, "已等待", "Elapsed"), Value: formatDurationShort(wait, en)},
					},
				},
			}
		}
		return nil

	case "builtin.tps":
		m := ctx.Metrics
		if m == nil {
			return nil
		}
		var displayTPS float64
		hasTPS := false
		isLive := false
		if m.Streaming && m.LiveTPS != nil && *m.LiveTPS > 0 {
			displayTPS = *m.LiveTPS
			hasTPS = true
			isLive = true
		} else if m.TPS != nil && *m.TPS > 0 {
			displayTPS = *m.TPS
			hasTPS = true
		} else if m.AvgTPS != nil && *m.AvgTPS > 0 {
			displayTPS = *m.AvgTPS
			hasTPS = true
		}
		if !hasTPS {
			return nil
		}
		formatted := formatTPSValue(displayTPS) + " tok/s"
		tone := "neutral"
		if isLive {
			tone = "primary"
		}
		rows := []DetailRowView{}
		if isLive {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "实时估算速率", "Live estimate"),
				Value: formatted,
				Tone:  "primary",
			})
		}
		if m.TPS != nil && *m.TPS > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "上步精确速率", "Last step exact"),
				Value: formatTPSValue(*m.TPS) + " tok/s",
			})
		}
		if m.AvgTPS != nil && *m.AvgTPS > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "回合平均速率", "Turn average"),
				Value: formatTPSValue(*m.AvgTPS) + " tok/s",
			})
		}
		if m.OutputTokens > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "本步输出 Token", "Step output tokens"),
				Value: formatCompactNumber(m.OutputTokens),
			})
		}
		if m.StepDurationMs != nil && *m.StepDurationMs > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "本步耗时", "Step duration"),
				Value: formatDurationShort(*m.StepDurationMs, en),
			})
		}
		return &ItemView{
			ID:         id,
			ProviderID: id,
			Text:       formatted,
			Tone:       tone,
			Dot:        isLive,
			Icon:       "gauge",
			Align:      align,
			Streaming:  isLive,
			Tooltip: ltext(
				en,
				"输出速率 "+formatted,
				"Output throughput "+formatted,
			),
			Detail: &DetailView{
				Title: ltext(en, "输出速率（TPS）", "Output Speed (TPS)"),
				Rows:  rows,
			},
		}

	case "builtin.context":
		tokens := ctx.Conversation.ContextTokens
		if tokens <= 0 {
			return nil
		}
		limit := ctx.Conversation.CompactAt
		text := "Ctx " + formatCompactNumber(tokens)
		tone := "neutral"
		dot := false
		rows := []DetailRowView{
			{Label: ltext(en, "当前上下文", "Current context"), Value: formatCompactNumber(tokens)},
		}
		if limit > 0 {
			pct := int(math.Round(float64(tokens) * 100 / float64(limit)))
			text = fmt.Sprintf("Ctx %d%%", pct)
			switch {
			case pct >= 85:
				tone = "danger"
				dot = true
			case pct >= 65:
				tone = "warning"
				dot = true
			}
			rows = append(rows,
				DetailRowView{Label: ltext(en, "自动压缩阈值", "Compaction threshold"), Value: formatCompactNumber(limit)},
				DetailRowView{Label: ltext(en, "占用比例", "Usage"), Value: fmt.Sprintf("%d%%", pct), Tone: tone},
			)
		}
		if ctx.Conversation.Compactions > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "已自动压缩", "Compactions"),
				Value: strconv.FormatInt(ctx.Conversation.Compactions, 10),
			})
		}
		tooltip := text
		if limit > 0 {
			tooltip = fmt.Sprintf("%s (%s / %s)", text, formatCompactNumber(tokens), formatCompactNumber(limit))
		}
		return &ItemView{
			ID:         id,
			ProviderID: id,
			Text:       text,
			Tone:       tone,
			Dot:        dot,
			Icon:       "layers",
			Align:      align,
			Tooltip:    tooltip,
			Detail: &DetailView{
				Title: ltext(en, "上下文用量", "Context Window"),
				Rows:  rows,
			},
		}

	case "builtin.cost":
		usage := ctx.Conversation.Usage
		if usage == nil || len(usage.Cost) == 0 {
			return nil
		}
		currencies := orderedCurrencies(usage.Cost)
		if len(currencies) == 0 {
			return nil
		}
		primary := formatCost(currencies[0], usage.Cost[currencies[0]])
		text := primary
		if len(currencies) > 1 {
			text = fmt.Sprintf("%s +%d", primary, len(currencies)-1)
		}
		rows := make([]DetailRowView, 0, len(currencies)+3)
		for _, cur := range currencies {
			rows = append(rows, DetailRowView{
				Label: cur,
				Value: formatCost(cur, usage.Cost[cur]),
			})
		}
		if usage.Input > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "累计输入", "Input tokens"),
				Value: formatCompactNumber(usage.Input),
			})
		}
		if usage.Output > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "累计输出", "Output tokens"),
				Value: formatCompactNumber(usage.Output),
			})
		}
		if usage.Cached > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "缓存命中", "Cached input"),
				Value: formatCompactNumber(usage.Cached),
			})
		}
		return &ItemView{
			ID:         id,
			ProviderID: id,
			Text:       text,
			Tone:       "neutral",
			Icon:       "coins",
			Align:      align,
			Tooltip:    ltext(en, "会话累计费用 "+primary, "Conversation cost "+primary),
			Detail: &DetailView{
				Title: ltext(en, "累计费用", "Estimated Cost"),
				Rows:  rows,
			},
		}

	case "builtin.branch":
		if ctx.Thread == nil || strings.TrimSpace(ctx.Thread.Branch) == "" {
			return nil
		}
		branch := strings.TrimSpace(ctx.Thread.Branch)
		short := truncateBranch(branch, 28)
		tone := "neutral"
		dot := false
		rows := []DetailRowView{
			{Label: ltext(en, "工作分支", "Branch"), Value: cleanSingleLine(branch, maxDetailValueRunes)},
		}
		action := &ActionView{
			Kind:  "copy",
			Value: cleanSingleLine(branch, maxActionValueRunes),
			Label: ltext(en, "复制分支名", "Copy branch"),
		}
		if ctx.Thread.Changes != nil && ctx.Thread.Changes.Files > 0 {
			tone = "primary"
			dot = true
			rows = append(rows, DetailRowView{
				Label: ltext(en, "未合并变更", "Changes"),
				Value: fmt.Sprintf("%d %s (+%d / -%d)",
					ctx.Thread.Changes.Files,
					ltext(en, "个文件", "files"),
					ctx.Thread.Changes.Added,
					ctx.Thread.Changes.Removed,
				),
				Tone: "primary",
			})
			action = &ActionView{
				Kind:  "open_changes",
				Label: ltext(en, "查看变更", "View changes"),
			}
		}
		if ctx.Thread.PullRequest != nil && ctx.Thread.PullRequest.Number > 0 {
			prVal := fmt.Sprintf("#%d", ctx.Thread.PullRequest.Number)
			if ctx.Thread.PullRequest.State != "" {
				prVal += " · " + ctx.Thread.PullRequest.State
			}
			rows = append(rows, DetailRowView{
				Label: "PR",
				Value: prVal,
			})
		}
		return &ItemView{
			ID:         id,
			ProviderID: id,
			Text:       short,
			Tone:       tone,
			Dot:        dot,
			Icon:       "git-branch",
			Align:      align,
			Tooltip:    cleanSingleLine(branch, maxItemTooltipRunes),
			Detail: &DetailView{
				Title: ltext(en, "工作区分支", "Workspace Branch"),
				Rows:  rows,
			},
			Action: action,
		}

	case "builtin.cache_rate":
		usage := ctx.Conversation.Usage
		if usage == nil || usage.Input <= 0 || usage.Cached <= 0 || usage.Cached+usage.CacheWrite > usage.Input {
			return nil
		}
		pct := int(math.Round(float64(usage.Cached) * 100 / float64(usage.Input)))
		tone := "neutral"
		if pct >= 60 {
			tone = "success"
		}
		text := fmt.Sprintf("Cache %d%%", pct)
		rows := []DetailRowView{
			{Label: ltext(en, "缓存命中率", "Cache hit rate"), Value: fmt.Sprintf("%d%%", pct), Tone: tone},
			{Label: ltext(en, "命中输入", "Cached read"), Value: formatCompactNumber(usage.Cached)},
		}
		if usage.CacheWrite > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "缓存写入", "Cache write"),
				Value: formatCompactNumber(usage.CacheWrite),
			})
		}
		rows = append(rows, DetailRowView{
			Label: ltext(en, "总输入", "Total input"),
			Value: formatCompactNumber(usage.Input),
		})
		return &ItemView{
			ID:         id,
			ProviderID: id,
			Text:       text,
			Tone:       tone,
			Icon:       "database",
			Align:      align,
			Tooltip:    ltext(en, "提示缓存命中率 "+fmt.Sprintf("%d%%", pct), "Prompt cache hit rate "+fmt.Sprintf("%d%%", pct)),
			Detail: &DetailView{
				Title: ltext(en, "缓存命中率", "Prompt Cache"),
				Rows:  rows,
			},
		}

	case "builtin.tokens":
		usage := ctx.Conversation.Usage
		if usage == nil || (usage.Input <= 0 && usage.Output <= 0) {
			return nil
		}
		text := fmt.Sprintf("↑%s ↓%s", formatCompactNumber(usage.Input), formatCompactNumber(usage.Output))
		rows := []DetailRowView{
			{Label: ltext(en, "输入 Token", "Input"), Value: formatCompactNumber(usage.Input)},
			{Label: ltext(en, "输出 Token", "Output"), Value: formatCompactNumber(usage.Output)},
		}
		if usage.Cached > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "缓存命中", "Cached"),
				Value: formatCompactNumber(usage.Cached),
			})
		}
		if usage.CacheWrite > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "缓存写入", "Cache write"),
				Value: formatCompactNumber(usage.CacheWrite),
			})
		}
		if usage.Reasoning > 0 {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "推理 Token", "Reasoning"),
				Value: formatCompactNumber(usage.Reasoning),
			})
		}
		return &ItemView{
			ID:         id,
			ProviderID: id,
			Text:       text,
			Tone:       "neutral",
			Icon:       "hash",
			Align:      align,
			Tooltip:    ltext(en, "累计 Token："+text, "Total tokens: "+text),
			Detail: &DetailView{
				Title: ltext(en, "Token 用量", "Token Usage"),
				Rows:  rows,
			},
		}

	case "builtin.model":
		label := strings.TrimSpace(ctx.Conversation.ModelLabel)
		if label == "" {
			label = strings.TrimSpace(ctx.Conversation.Model)
		}
		if label == "" {
			return nil
		}
		text := cleanSingleLine(label, 30)
		effort := strings.TrimSpace(ctx.Conversation.Effort)
		if effort != "" {
			text = cleanSingleLine(label+" · "+effort, 36)
		}
		rows := []DetailRowView{
			{Label: ltext(en, "当前模型", "Model"), Value: cleanSingleLine(label, maxDetailValueRunes)},
		}
		if ctx.Conversation.Model != "" && ctx.Conversation.Model != label {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "模型标识", "Model ID"),
				Value: cleanSingleLine(ctx.Conversation.Model, maxDetailValueRunes),
			})
		}
		if effort != "" {
			rows = append(rows, DetailRowView{
				Label: ltext(en, "思考深度", "Effort"),
				Value: effort,
			})
		}
		roleLabel := ltext(en, "讨论串", "Thread")
		if ctx.Conversation.Role == "coordinator" {
			roleLabel = ltext(en, "协调器", "Coordinator")
		}
		rows = append(rows, DetailRowView{
			Label: ltext(en, "会话类型", "Role"),
			Value: roleLabel,
		})
		return &ItemView{
			ID:         id,
			ProviderID: id,
			Text:       text,
			Tone:       "neutral",
			Icon:       "sparkles",
			Align:      align,
			Tooltip:    cleanSingleLine(text, maxItemTooltipRunes),
			Detail: &DetailView{
				Title: ltext(en, "模型与思考深度", "Model & Effort"),
				Rows:  rows,
			},
		}

	case "builtin.active_threads":
		if ctx.Conversation.Role != "coordinator" {
			return nil
		}
		active := ctx.Project.ActiveThreads
		tone := "neutral"
		dot := false
		var text string
		if active > 0 {
			tone = "primary"
			dot = true
			text = ltext(en, fmt.Sprintf("%d 个运行中", active), fmt.Sprintf("%d active", active))
		} else {
			text = ltext(en, "0 运行中", "0 active")
		}
		return &ItemView{
			ID:         id,
			ProviderID: id,
			Text:       text,
			Tone:       tone,
			Dot:        dot,
			Icon:       "activity",
			Align:      align,
			Tooltip:    ltext(en, fmt.Sprintf("当前项目活跃讨论串：%d", active), fmt.Sprintf("Active threads in project: %d", active)),
			Detail: &DetailView{
				Title: ltext(en, "活跃讨论串", "Active Threads"),
				Rows: []DetailRowView{
					{Label: ltext(en, "项目", "Project"), Value: cleanSingleLine(ctx.Project.Name, maxDetailValueRunes)},
					{Label: ltext(en, "运行中数量", "Running"), Value: strconv.Itoa(active), Tone: tone},
				},
			},
		}
	}

	return nil
}
