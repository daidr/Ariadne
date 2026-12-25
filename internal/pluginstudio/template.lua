local name = { ["zh-CN"] = "生成速度", en = "Speed" }

local function render(ctx)
  local speed = (ctx.metrics or {}).tps
  if not speed then return {} end

  local slow = speed < 20
  return {
    id = "speed",
    icon = "gauge",
    text = string.format("%.1f t/s", speed),
    tone = slow and "warning" or "success",
  }
end

return {
  version = 1,
  id = "speed-bar",
  name = name,
  status_bars = {{
    kind = "speed-bar", title = name, render = render,
  }},
}
