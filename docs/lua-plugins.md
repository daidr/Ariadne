# Lua 插件

## 在 Web 中编写状态栏插件

从「设置 → 插件 → 新建插件」打开 [单文件模板](../internal/pluginstudio/template.lua)。编辑器自动保存草稿。试运行会覆盖无指标、低速、正常速度和滑块选中的样例。「当前 / 草稿」切换的是预览；「应用到全局」会重新检查该版草稿，然后更新已打开的讨论串。已关闭的状态栏或隐藏的条目仍保持关闭。

- 首版仅接受一个纯展示的 `status_bars`，最多 16 KiB、32 个 Web 插件。保留模板的名称结构和相同的 `id`、`kind`；宿主为每份草稿分配独立标识。Web 编辑器不修改路径插件。
- `render(ctx, cfg)` 只接收 `ctx.metrics` 和空配置。指标可能缺失，可用字段见 [StatusBarMetricsContext](../sdk/statusbar.go)。可以使用局部变量、条件、算术、比较、逻辑、`string.format`（最多 8 个参数）和 `math.floor/ceil/min/max/abs/sqrt/pow`。不支持赋值修改、循环、字符串拼接、调用自定义函数和外部 I/O。
- 返回单个表，字段为字符串 `id`、`text`，以及可选的 `icon`、`tone`、`tooltip`、`align`；空表表示隐藏。图标和颜色由[状态栏规则](../internal/statusbar/sanitize.go)限定。预览使用示例数据，正式运行只传入实际指标。两者均在独立进程执行；限制并发、输入、表达式和时间，Go 内存目标不是操作系统硬上限。
- 每个插件保留最近 24 条会话消息。发送时会把当前源码、诊断、消息和请求发给所选的内置 OpenAI 兼容或 Anthropic API 模型，不附带项目工具或宿主设置。不要在源码和消息中填写凭据。AI 只能修改草稿。
- 应用后可以恢复上一版，首次启用可以撤销。运行时报错会回退或停用，草稿仍然保留。若另一个窗口先保存了冲突的修改，查看差异后再选择要保留的版本。

## 从本机路径加载插件

Go 后端加载绝对路径指向的 `.lua` 文件，也可指定包含 `plugin.lua` 的目录。文件返回一个表，
包含 `version = 1`、唯一的 `id`、本地化 `name` 以及一个或多个 provider。标识可包含字母、
数字、点、下划线和连字符，并以字母或数字开头。名称和标题需要 `zh-CN`，可同时提供 `en`。

```lua
local title = { ["zh-CN"] = "文档搜索", en = "Docs search" }
local origin = "https://search.example.com"

return {
  version = 1,
  id = "docs-search",
  name = title,
  searches = {{
    kind = "docs-search",
    title = title,
    search = function(query, limit)
      local response = ariadne.http({
        url = origin .. "/search",
        method = "POST",
        headers = { ["Content-Type"] = "application/json" },
        body = ariadne.json_encode({ query = query, limit = limit }),
      })
      assert(response.status == 200, "搜索服务返回 " .. response.status)
      return ariadne.json_decode(response.body).results
    end,
  }},
}
```

## 设置与顶层生命周期

各组都是数组。每个 provider 需要 `kind` 和 `title`。模型、搜索、通知、来源、托管和仪表盘可以声明
`settings = { type = "object", properties = { ... }, required = { ... } }`，字段可用
`secret = true` 标记密钥（密钥字段不能提供默认值），也可用 `networkOrigin = true` 标记非密钥的字符串地址字段（宿主在保存设置时校验其为合法的 `http(s)://` 地址）。

插件也可以在返回表的顶层声明同样的 `settings` schema，以及可选的顶层函数：

- `ready(settings)`：返回布尔值，用于判断插件是否已就绪（例如已填写 Token，或本机环境变量 / CLI 可用）。宿主按配置快照缓存结果 5 秒，单次调用限时 2 秒，允许调用 `ariadne.env`、`ariadne.exec` 与 HTTP。
- `validateSettings(settings)`：保存插件设置前校验。返回 `true` / `nil` 表示通过，返回错误文案、`false` 或 `{ ok = false, error = "..." }`（或本地化 `message`）表示拒绝。限时 100 毫秒，禁止 I/O。

回调可使用 `ariadne.settings()` 读取该插件当前的设置。来源或托管 provider 若依赖插件设置或 `ready()` 状态，可声明 `requiresPluginSettings = true`，就绪后即可在来源选择器里选用；通过 `pluginFields = { "token" }` 可标注与插件设置共用的兼容字段。

## Provider 分组

| 组            | 说明与回调                                                                                                                                                                                                                                                                               |
| ------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `searches`    | `search(query, limit, settings)` 返回 `{title, url, snippet}` 组成的数组或 `{answer, results}` 对象；可选 `check(settings)` 用于连接测试（返回布尔值或 `{ok, status, message}`）。支持声明 `settings` 与 `description`。                                                                 |
| `models`      | `stream(settings, request, emit)` 调用 `emit(part)`，结束时发送 `{type="finish", reason="stop"}`。可选 `models(settings, headers)`、`check(settings)`、`describe(settings, request)` 和 `search(settings, request)`。                                                                    |
| `dashboards`  | `fetch(settings, projectId)` 返回键名对应各组数据的表。                                                                                                                                                                                                                                  |
| `links`       | `match(url)` 返回标签字符串、`{kind, label, reference, repositoryUrl}` 对象或 `nil`；`preview(url)` 返回预览对象（支持 `LinkPreview` / PR / Issue 完整字段）或 `nil`。                                                                                                                   |
| `contexts`    | 提供只读引用来源。`list(settings, path)` 返回 `{name, kind}` 数组，`kind` 为 `file` 或 `directory`。`read(settings, path, maxBytes)` 返回 Lua 字节串。可选 `check(settings)`、`browse(settings, folder)`。                                                                               |
| `notifiers`   | 离线通知渠道。`send(settings, payload)` 发送通知，`payload` 包含 `{event, title, body, url, projectId, projectName, threadId, threadTitle, tag, needsMe, at}`；可选 `check(settings)` 用于连接或发送测试（返回布尔值或 `{ok, status, message}`）。支持声明 `settings` 与 `description`。 |
| `status_bars` | 状态栏扩展。`render(context, settings)` 返回状态栏条目；可选 `check(settings)`，支持声明 `scope`、`cacheScope`、`minIntervalSec`、`events` 和 `usesNetwork`。                                                                                                                            |
| `hostings`    | 自定义 Git 托管平台，完整接入共享裸仓库克隆、讨论串 worktree、推送/PR/CI 检查、Issue 跟踪与链接预览。详见下文。                                                                                                                                                                          |

模型请求、流式事件、仓库/Issue/链接预览和返回对象字段沿用 `sdk/` 目录下的 Go SDK JSON 字段定义（如 [model.go](../sdk/model.go)、[capabilities.go](../sdk/capabilities.go)、[link.go](../sdk/link.go)）。
`describe` 的结果会进入请求追踪，应省略密钥。使用 `ariadne.array()` 表示空数组，
使用 `ariadne.null` 在表里保存 JSON 的 `null`。普通空表会编码为 JSON 对象。

## 自定义 Git 托管平台（`hostings`）

在 `hostings` 组中声明 provider 后，宿主会自动完成以下能力：

- 自动向托管来源 `settings` 注入 `storageDirectory` 字段，并向插件顶层 `settings` 注入默认存储目录字段；同时接入目录浏览、新建来源默认值以及变更存储目录时的活跃工作区保护。
- 由宿主 `local.Hosted` 管理本地共享裸仓库、讨论串独立 worktree、对象存储、`git fetch` 与安全 `git push`（禁用凭证助手、禁止向 Agent 子进程暴露凭据、自动脱敏输出）。
- 自动缓存仓库元数据 5 分钟，缓存 `gitAuth` 凭据（默认 5 分钟，上限 30 分钟），并在未提供 `checks` 回调时兜底返回空检查列表。
- 若同时声明 `matchLink` 与 `previewLink`，宿主自动注册对应的 `LinkProvider`，并维护多实例连接租约表（按连接/关闭自动增删）。

### 回调函数

必填回调：

- `resolve(settings)`（100ms，禁止 I/O）：解析来源配置并返回：
  - `remoteUrl`（必填，`http://` 或 `https://`，禁止内嵌用户名密码，禁止 `file://`）
  - `webUrl`（必填，`http://` 或 `https://`）
  - `path`（必填，安全仓库路径，如 `"owner/repo"` 或 `"group/sub/repo"`）
  - `remote`（可选，默认等于 `path`）
  - `issuesWebUrl`（可选，默认 `webUrl .. "/issues"`）
  - `namespace`（可选，字符串数组，用于多实例本地存储隔离，如 `{ "git.example.com" }`）
  - `instance`（可选，实例根地址，默认取 `webUrl` 的 origin，用于凭据分组与多实例链接匹配）
  - `repo`（可选，任意 JSON 可序列化对象，原样透传给后续回调的 `resolved.repo`）
- `repository(settings, resolved)`：返回 `{ defaultBranch = "main", isPublic = false }`。

可选回调：

- `validateSettings(values, previous)`（100ms，禁止 I/O）：保存来源设置前校验。
- `gitAuth(settings, resolved)`：返回 Git HTTP 传输凭据或 `nil`（公开仓库免鉴权）。支持：
  - Basic：`{ user = "x-access-token", token = "...", ttlSec = 300 }`
  - Bearer：`{ bearer = "...", ttlSec = 300 }`
  - 自定义请求头：`{ headers = { ["X-Custom-Auth"] = "..." }, redact = { "..." }, ttlSec = 300 }`
- PR / MR 能力：
  - `pullRequestFor(settings, resolved, branch)` → `PullRequestInfo` 或 `nil`
  - `pullRequest(settings, resolved, number)` → `PullRequestInfo`
  - `openPullRequest(settings, resolved, input)` → `PullRequestInfo`（`input.base` 留空时宿主会自动填入默认分支）
  - `mergePullRequest(settings, resolved, number, method, headSha)` → `{ kind = "merged"|"moved"|"conflict"|"refused", sha?, detail? }`
- CI 检查与日志：
  - `checks(settings, resolved, sha)` → `CheckInfo[]`（最多 500 条）
  - `checkLog(settings, resolved, id)` → 日志字符串（建议配合 `ariadne.http_tail` 流式拉取尾部 20,000 UTF-16 字符；宿主会自动脱敏凭据）
- Issue 跟踪（提供 `issues` 或 `issue` 即自动启用 `tracker` 能力）：
  - `issues(settings, resolved, query)` → `IssueSummary[]`
  - `issue(settings, resolved, number)` → `IssueDetail`
  - `commentIssue(settings, resolved, number, body)` → `IssueComment`
  - `setIssueState(settings, resolved, number, state, reason)` → `IssueSummary`
- 内置链接预览（`matchLink` 与 `previewLink` 必须成对声明，可选 `linkTitle` 本地化标题）：
  - `matchLink(url, instances)`（100ms，禁止 I/O）：`instances` 为当前已连接实例的公开摘要数组 `{ instance, webUrl, path, remote }`（不含密钥）。返回标签字符串、`{ kind, label, reference, repositoryUrl }` 或 `nil`。
  - `previewLink(url, ctx)`（10s，允许 I/O）：`ctx = { instances, credentials }`，`credentials` 仅包含与当前链接前缀匹配的实例快照 `{ instance, webUrl, path, remote, settings }`（精确匹配仓库的条目排在前面）。返回 `LinkPreview` 或 `nil`。

### 自建 Git 托管插件示例

```lua
local title = { ["zh-CN"] = "Gitea 仓库", en = "Gitea repository" }

local function resolveToken(cfg)
  if cfg and cfg.token and cfg.token ~= "" then return cfg.token end
  local ps = ariadne.settings()
  if ps and ps.token and ps.token ~= "" then return ps.token end
  return ariadne.env("GITEA_TOKEN")
end

local function api(cfg, resolved, method, path, body)
  local headers = { ["Accept"] = "application/json" }
  local token = resolveToken(cfg)
  if token then headers["Authorization"] = "token " .. token end
  local req = { url = resolved.instance .. "/api/v1" .. path, method = method, headers = headers }
  if body ~= nil then
    headers["Content-Type"] = "application/json"
    req.body = ariadne.json_encode(body)
  end
  local res = ariadne.http(req)
  assert(res.status >= 200 and res.status < 300, "Gitea API HTTP " .. tostring(res.status))
  return ariadne.json_decode(res.body)
end

return {
  version = 1,
  id = "gitea-hosting",
  name = { ["zh-CN"] = "Gitea 托管", en = "Gitea Hosting" },
  settings = {
    type = "object",
    fieldOrder = { "instance", "token" },
    properties = {
      instance = { type = "string", title = { ["zh-CN"] = "默认实例", en = "Default instance" } },
      token = { type = "string", secret = true, title = { ["zh-CN"] = "访问令牌", en = "Access token" } },
    },
  },
  ready = function(values)
    return (values.token ~= nil and values.token ~= "") or ariadne.env("GITEA_TOKEN") ~= nil
  end,
  hostings = {{
    kind = "gitea",
    title = title,
    requiresPluginSettings = true,
    pluginFields = { "token" },
    settings = {
      type = "object",
      required = { "repository" },
      fieldOrder = { "repository", "instance", "token" },
      properties = {
        repository = { type = "string", title = { ["zh-CN"] = "仓库", en = "Repository" } },
        instance = { type = "string", title = { ["zh-CN"] = "实例地址", en = "Instance URL" } },
        token = { type = "string", secret = true, title = { ["zh-CN"] = "访问令牌", en = "Access token" } },
      },
    },
    resolve = function(cfg)
      local ps = ariadne.settings() or {}
      local inst = (cfg.instance and cfg.instance ~= "" and cfg.instance) or ps.instance or "https://gitea.example.com"
      inst = inst:gsub("/+$", "")
      local owner, name = cfg.repository:match("^([^/]+)/([^/]+)$")
      assert(owner and name, "仓库格式应为 owner/name")
      local host = inst:match("^https?://([^/]+)")
      return {
        remoteUrl = inst .. "/" .. owner .. "/" .. name .. ".git",
        webUrl = inst .. "/" .. owner .. "/" .. name,
        path = owner .. "/" .. name,
        namespace = { host },
        instance = inst,
        repo = { owner = owner, name = name },
      }
    end,
    gitAuth = function(cfg)
      local token = resolveToken(cfg)
      if not token then return nil end
      return { user = "x-access-token", token = token, ttlSec = 300 }
    end,
    repository = function(cfg, resolved)
      local data = api(cfg, resolved, "GET", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name)
      return { defaultBranch = data.default_branch or "main", isPublic = not data.private }
    end,
    pullRequestFor = function(cfg, resolved, branch)
      local list = api(cfg, resolved, "GET", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/pulls?state=all")
      for _, pr in ipairs(list) do
        if pr.head and pr.head.ref == branch then
          return {
            number = pr.number, url = pr.html_url, title = pr.title,
            state = pr.merged and "merged" or pr.state,
            headSha = pr.head.sha, base = pr.base.ref,
          }
        end
      end
      return nil
    end,
    openPullRequest = function(cfg, resolved, input)
      local pr = api(cfg, resolved, "POST", "/repos/" .. resolved.repo.owner .. "/" .. resolved.repo.name .. "/pulls", {
        title = input.title, body = input.body, head = input.branch, base = input.base,
      })
      return {
        number = pr.number, url = pr.html_url, title = pr.title,
        state = "open", headSha = pr.head.sha, base = pr.base.ref,
      }
    end,
  }},
}
```

## 内置 `ariadne` 工具库

- `ariadne.http({url, method, headers, body}[, onChunk])`：发起 `http://` 或 `https://` 请求（拒绝内嵌用户名密码的 URL），返回 `{status, headers, body}`。传入 `onChunk(chunk, status)` 时流式回调原始字节片段并省略 `body`。默认不自动跟随重定向。
- `ariadne.http_sse({url, method, headers, body}, onEvent)`：按 SSE 协议切帧，对 2xx 响应为每条数据事件调用 `onEvent({event, data}, status)`（返回 `false` 可提前中止）；非 2xx 响应返回 `{status, headers, body}`。
- `ariadne.http_tail({url, method, headers, body}[, opts])`：流式拉取大日志并仅保留末尾 UTF-16 字符（避免完整缓存大文件）。`opts` 支持 `limit`（默认 `20000`，上限 `1000000`）、`followRedirects`（默认 `true`，最多 5 跳，禁止从 `https` 降级到 `http`）和 `stripAuthOnCrossOrigin`（默认 `true`，跨域重定向自动剥离 `Authorization`、`Private-Token`、`Cookie`）。
- `ariadne.env(name)`：读取宿主机环境变量（去除首尾空白；未设置或空白返回 `nil`）。
- `ariadne.exec(argv[, opts])`：以参数数组直接执行本机命令（不经过 shell），用于探测本机凭据 CLI（如 `gh`、`glab`、`tea`）等。`opts` 支持 `timeoutMs`（默认 `10000`，范围 `100..30000`）和 `env`（最多 32 项）。返回 `{exitCode, stdout, stderr}`；命令不存在或退出码为 `127` 且无 stdout 时返回 `nil`。单次调用最多执行 8 次。
- `ariadne.json_encode(value)` / `ariadne.json_decode(text)`：JSON 编解码。
- `ariadne.url_encode(text)`：URL 查询/路径段编码。
- `ariadne.base64_encode(text)`：标准 Base64 编码。
- `ariadne.now()`：当前 Unix 秒级时间戳。
- `ariadne.array()` / `ariadne.null` / `ariadne.settings()`：空数组标记、JSON `null` 标记、当前插件顶层设置。

## 运行边界与安全说明

- 插件脚本加载时编译，调用期间运行在池化复用的隔离 Lua 状态中（每次调用重置全局表，全局变量和闭包状态不跨调用留存）。脚本可使用基础函数和 `table`、`string`、`math`。
- 插件声明加载阶段，以及纯解析/匹配/校验回调（`match`、`matchLink`、`describe`、`resolve`、`validateSettings`）禁止执行 HTTP、`ariadne.env` 和 `ariadne.exec`，且限时 100 毫秒。
- 运行时 HTTP 不再要求在静态 `network` 或 `networkOrigin` 中预先声明域名白名单（保留对既有 `network` / `networkOrigin` 字段的解析与格式校验，保持向后兼容），但仍拒绝非 `http`/`https` 协议及含内嵌凭据的 URL。
- 宿主对单次调用时长、并发数、HTTP 次数/体积、命令调用次数与输出大小设有上限；取消和卸载会中断正在执行的 Lua、HTTP 或子进程。
- 凭据脱敏与高风险操作审批由宿主强制执行：`secret = true` 字段与 `gitAuth` 凭据不会回显、不会泄露给 Agent 子进程，并自动从报错与日志中脱敏；向公开仓库推送、合入 PR 和写 Issue 操作仍由宿主审批策略把关。
- Lua 插件运行于用户本机信任边界内，仅应加载来自可信来源的脚本。
