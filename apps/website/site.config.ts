import { defineSite } from 'nsgo-website/config';

const repo = 'https://github.com/nsgo-dev/nsgo-terminal';

const luaSnippet = `-- ~/.config/weft/init.lua
-- Live GUI settings (weft.set is an identical alias)
weft.setting("dark_theme", "TokyoNight")
weft.setting("font_size", 13.5)
weft.setting("cursor_style", "bar")
weft.setting("quick_terminal_enabled", true)
weft.setting("quick_terminal_hotkey", "alt+grave")

-- Chord keymaps (tmux-style prefix)
weft.bind("ctrl+a>|", "pane.split", { direction = "right" })
weft.bind("ctrl+a>-", "pane.split", { direction = "below" })
weft.bind("ctrl+a>h", "pane.focus", { direction = "left" })
weft.bind("ctrl+a>l", "pane.focus", { direction = "right" })
weft.bind("ctrl+a>z", "pane.zoom")

-- Exclusive resize mode
weft.mode("repeat", { exclusive = true })
weft.bind("ctrl+a>r",      "client.mode.enter", { name = "repeat" })
weft.bind("repeat/h",      "pane.resize", { direction = "left", amount = 5 })
weft.bind("repeat/l",      "pane.resize", { direction = "right", amount = 5 })
weft.bind("repeat/escape", "client.mode.exit")

-- Custom Lua action (appears in Command Palette under Lua)
weft.action({
  name = "workspace.dev",
  description = "Open a side-by-side split pane",
  run = function(ctx)
    weft.client.queue("pane.split", { direction = "right" })
  end,
})`;

const cliSnippet = `# Start or connect to the persistent Weft server
weft server start

# Open a workspace recipe or built-in Browser / Git Diff split
weft recipe open agent-dev --dir ~/project
weft diff --staged --split right

# Execute synchronously inside a shell pane with exact exit code
weft exec -b blk_01j9 -- go test -race ./...

# Queue an agent prompt safely and inspect live coding agents
weft send -b blk_01j9 --submit "Summarize test results"
weft agent status --json

# Audit config, shell integration, and agent hooks
weft config doctor`;

export default defineSite({
	languages: ['en', 'zh'],
	name: 'Weft',
	title: {
		en: 'Weft — Cross-Platform Persistent Terminal Multiplexer',
		zh: 'Weft — 跨平台持久化终端复用器',
	},
	description: {
		en: 'A persistent, server-client terminal emulator and multiplexer built with NSGo and libghostty-vt in pure Go. Native on macOS, Linux, Windows, iOS, Android, and Web/WASM.',
		zh: '基于 NSGo 与 libghostty-vt、纯 Go 零 cgo 打造的持久化服务端-客户端终端复用器，原生覆盖 macOS、Linux、Windows、iOS、Android 与 Web/WASM。',
	},
	logo: './src/assets/logo.png',
	favicon: '/favicon.svg',
	customCss: ['./src/styles/weft.css'],
	repo,
	branch: 'main',
	path: 'apps/website',
	editLink: true,
	changelog: false,
	share: { cards: false },
	community: [
		{
			label: 'NSGo',
			note: { en: 'Cross-platform native UI engine powering Weft', zh: '驱动 Weft 的跨平台原生 UI 引擎' },
			href: 'https://nsgo.dev',
			icon: 'nsgo',
		},
		{
			label: { en: 'NSGo Telegram', zh: 'NSGo Telegram 群组' },
			note: '@nsgo_dev',
			href: 'https://t.me/nsgo_dev',
			icon: 'telegram',
		},
		{
			label: 'Awesome NSGo',
			note: { en: 'Apps, libraries, and ecosystem resources', zh: '应用、库与生态资源' },
			href: 'https://awesomensgo.dev/',
			icon: 'star',
		},
	],
	docs: {
		dir: '../../docs/public',
		sidebar: [
			{
				label: { en: 'Getting Started', zh: '快速开始' },
				items: ['docs', 'docs/quick-start', 'docs/mobile'],
			},
			{
				label: { en: 'Reference', zh: '使用参考' },
				items: ['docs/cli', 'docs/config'],
			},
			{
				label: { en: 'Agents & Architecture', zh: 'Agent 与架构' },
				items: ['docs/agents', 'docs/architecture'],
			},
			{
				label: { en: 'Build with Weft', zh: '基于 Weft 构建' },
				items: ['docs/embed'],
			},
		],
	},
	home: {
		status: {
			en: 'Pure Go · libghostty-vt · NSGo',
			zh: '纯 Go 零 cgo · libghostty-vt · NSGo',
		},
		headline: {
			en: ['One terminal server,', 'every screen in sync.'],
			zh: ['一个终端服务端，', '全平台实时同步。'],
		},
		lead: {
			en: 'Weft separates persistent terminal sessions from every GUI and CLI client. Attach from desktop, mobile, browser, or AI coding agents over Unix sockets, TCP, WebSocket with QR pairing, or OpenSSH stdio.',
			zh: 'Weft 将持久化终端服务端与任意 GUI / CLI 客户端解耦。通过 Unix Socket、TCP、扫码配对 WebSocket 或 OpenSSH stdio，在桌面端、移动端、浏览器与 AI 编程 Agent 间实时同步同一会话。',
		},
		actions: [
			{ label: { en: 'Quick Start', zh: '快速开始' }, href: 'docs/quick-start/', variant: 'primary', icon: 'rocket' },
			{ label: { en: 'Read the Docs', zh: '阅读文档' }, href: 'docs/', variant: 'secondary', icon: 'open-book' },
			{ label: 'GitHub', href: repo, variant: 'secondary', icon: 'github' },
		],
		chips: {
			en: ['macOS', 'Linux', 'Windows', 'iOS', 'Android', 'Web / WASM'],
			zh: ['macOS', 'Linux', 'Windows', 'iOS', 'Android', 'Web / WASM'],
		},
		visual: './src/components/TerminalHero.tsx',
		sections: {
			en: [
				{
					type: 'component',
					component: './src/components/WeftWorkbench.tsx',
				},
				{
					type: 'features',
					id: 'features',
					eyebrow: 'Capabilities',
					title: 'Built for persistent sessions and agentic workflows',
					text: 'Every pane, split tree, scrollback buffer, and agent signal lives on the Weft server—so closing a window or switching networks never interrupts your work.',
					items: [
						{
							icon: 'server-bolt',
							title: 'Live Sync, Auto Shell Integration & Recovery',
							text: 'Sessions survive restarts and network drops with libghostty-vt mirroring, dimmed scrollback snapshot recovery, and zero-dotfile OSC 133/7 integration for zsh, bash, and fish.',
						},
						{
							icon: 'bot-sparkle',
							title: '8-Agent Status, Prompt Queue & Unread Jump',
							text: 'Zero-config detection for Claude Code, Codex, Gemini CLI, OpenCode, Aider, Goose, Amp, and Cursor Agent—with OSC 26/99/7501, blocked-safe Prompt Queue, Notification Ring, and Cmd+Shift+U jump.',
						},
						{
							icon: 'columns',
							title: 'Built-In Browser, Diff, Markdown & Recipes',
							text: 'Open WebView Browser, live Git Diff, Markdown, and File Viewer panes inside any split tree, launch Workspace Recipes (agent-dev, agent-review, web-preview), and drag-reorder tabs or sessions.',
						},
						{
							icon: 'sliders',
							title: 'Quick Terminal, Git & Port Badges',
							text: 'Drop-down Global Quick Terminal (Alt+`), Menu Bar Tray alerts, live sidebar Git branch/dirty badges, clickable Listening Ports opening Browser splits, plus Inspector, Snippets, and Vim Copy Mode.',
						},
						{
							icon: 'code-sparkle',
							title: 'Lua 5.1 Config & Ghostty Import',
							text: 'Configure live settings, chord keymaps, exclusive modes, Remote Control Guard, and Command Palette actions in init.lua—or import existing Ghostty, Kitty, and Alacritty configs.',
						},
						{
							icon: 'plug-bolt',
							title: 'Pure Go, Zero cgo & Multi-Transport',
							text: 'Unix sockets, TCP, OpenSSH stdio, remote bootstrap (weft server install), WebSocket QR pairing with per-device tokens—plus weft cp and weft forward.',
						},
					],
				},
				{
					type: 'split',
					eyebrow: 'Configuration',
					title: 'Programmable Lua keymaps and live settings',
					text: 'Define live settings, tmux-style chords, exclusive resize modes, and custom Command Palette actions in Lua 5.1—validated with weft config check and inspectable with weft keymap.',
					items: [
						{
							icon: 'keyboard',
							title: 'Chord Sequences & Exclusive Modes',
							text: 'Bind chords like ctrl+a>| or enter isolated modes such as repeat with repeat/h and repeat/escape bindings.',
						},
						{
							icon: 'layers',
							title: 'Direct RPC & Client Action Queues',
							text: 'Call any server JSON-RPC method with weft.call and dispatch ordered client actions via weft.client.queue.',
						},
						{
							icon: 'sliders',
							title: 'Live GUI Settings & Ghostty/Kitty/Alacritty Import',
							text: 'Apply themes, Quick Terminal hotkey, tray icon, and Remote Control Guard live—or run weft import ghostty --apply.',
						},
					],
					code: { lang: 'lua', code: luaSnippet },
				},
				{
					type: 'split',
					eyebrow: 'Automation & Agents',
					title: 'Scriptable CLI for humans and AI coding agents',
					text: 'Every workspace operation is exposed through a JSON-capable CLI and JSON-RPC 2.0 control protocol. Execute commands in-pane, queue prompts safely, message across agent panes, and capture rendered buffers.',
					items: [
						{
							icon: 'terminal',
							title: 'In-Pane Exec, Recipes & Built-In Panes',
							text: 'Run weft exec for exact exit codes, weft recipe open for multi-pane layouts, weft browser/diff/view/markdown for side-by-side panes, and weft config doctor to audit everything.',
						},
						{
							icon: 'activity',
							title: 'Prompt Queue, Agent Inbox & Live Events',
							text: 'Queue prompts with weft send --submit, message panes via weft agent message/inbox, and stream status transitions with weft events and weft wait.',
						},
						{
							icon: 'bell-ring',
							title: 'One-Command Hooks & Skill Setup',
							text: 'Run weft agent hooks install all for native Claude/Codex/Gemini status hooks and weft skill setup to teach coding agents the CLI.',
						},
					],
					code: { lang: 'bash', code: cliSnippet },
				},
				{
					type: 'cards',
					eyebrow: 'Cross-Platform',
					title: 'Six targets, one codebase',
					text: 'Built on NSGo’s native UI engine and pure Go transport stack—connect to the same persistent Weft server from any device.',
					columns: 3,
					items: [
						{ icon: 'laptop', title: 'macOS', text: 'Native Apple Silicon & Intel GUI with Unix socket, OpenSSH stdio, and embedded WebSocket pairing on port 7502.' },
						{ icon: 'app-window', title: 'Windows', text: 'Native Windows GUI and CLI with zero-cgo pure Go builds, OpenSSH stdio, and WebSocket pairing.' },
						{ icon: 'terminal', title: 'Linux', text: 'Native Linux GUI plus headless weft server daemon with Unix socket, TCP, WebSocket, and OpenSSH stdio.' },
						{ icon: 'smartphone', title: 'iOS', text: 'QR-paired WebSocket client with auto-reconnect, one-tap agent approval bar, Snippets, Quick-Select, and touch keys.' },
						{ icon: 'blocks', title: 'Android', text: 'Pure Go arm64 WebSocket client with QR pairing, direct ws:// token connect, Power Tools strip, and live status badges.' },
						{ icon: 'globe', title: 'Web / WASM', text: 'Run the Weft client in any browser over WebSocket mirroring.' },
					],
				},
				{
					type: 'end',
					logo: './src/assets/logo.svg',
					title: 'Start multiplexing with Weft',
					text: 'Start the persistent server, open the native app, and configure your Lua keymaps and AI coding agents in minutes.',
					actions: [
						{ label: 'Quick Start', href: 'docs/quick-start/', variant: 'primary', icon: 'rocket' },
						{ label: 'GitHub', href: repo, variant: 'secondary', icon: 'github' },
					],
				},
			],
			zh: [
				{
					type: 'component',
					component: './src/components/WeftWorkbench.tsx',
				},
				{
					type: 'features',
					id: 'features',
					eyebrow: '核心能力',
					title: '为持久化会话与 Agent 工作流而生',
					text: '每个窗格、分屏树、回滚缓冲区与 Agent 状态信号都驻留在 Weft 服务端——关闭窗口或切换网络均不中断任务。',
					items: [
						{
							icon: 'server-bolt',
							title: '多端同步、自动 Shell 集成与快照恢复',
							text: '会话在重启和网络切换后持续存活，通过 libghostty-vt 镜像同步、暗化回滚快照恢复，并为 zsh/bash/fish 自动注入免改 dotfiles 的 OSC 133/7 集成。',
						},
						{
							icon: 'bot-sparkle',
							title: '8 款 Agent、提示词队列与未读直达',
							text: '零配置检测 Claude Code、Codex、Gemini CLI、OpenCode、Aider、Goose、Amp 与 Cursor Agent，支持 OSC 26/99/7501、防误触提示词队列、通知边框环与 Cmd+Shift+U 跳转。',
						},
						{
							icon: 'columns',
							title: '内置浏览器、Diff、Markdown 与工作区模板',
							text: '在任意分屏树中打开原生 WebView 浏览器、实时 Git Diff、Markdown 与文件查看器，一键应用工作区模板（agent-dev/agent-review/web-preview），并支持拖拽重排标签与会话。',
						},
						{
							icon: 'sliders',
							title: '全局 Quick Terminal、Git 与端口徽章',
							text: '提供全局下拉 Quick Terminal（Alt+`）、菜单栏托盘告警计数、侧边栏实时 Git 分支/脏状态、可点击打开浏览器的监听端口筹码，以及检查器、命令片段与 Vim 复制模式。',
						},
						{
							icon: 'code-sparkle',
							title: 'Lua 5.1 配置与 Ghostty 导入',
							text: '在 init.lua 中配置实时选项、和弦键位、独占模式、远程控制守卫与命令面板自定义动作，并支持一键导入 Ghostty、Kitty 与 Alacritty 配置。',
						},
						{
							icon: 'plug-bolt',
							title: '纯 Go 零 cgo 与多传输协议',
							text: '支持 Unix Socket、TCP、OpenSSH stdio、远端部署（weft server install）及扫码配对 WebSocket，内置 weft cp 与 weft forward。',
						},
					],
				},
				{
					type: 'split',
					eyebrow: '配置与快捷键',
					title: '可编程的 Lua 键位与实时设置',
					text: '用简洁的 Lua 5.1 定义实时生效选项、tmux 风格和弦键、独占调整模式与自定义命令面板动作，通过 weft config check 校验并用 weft keymap 随时查看。',
					items: [
						{
							icon: 'keyboard',
							title: '和弦按键与独占模式',
							text: '支持 ctrl+a>| 等多步和弦按键，以及 repeat/h、repeat/escape 等独占模式绑定，不离键盘完成布局微调。',
						},
						{
							icon: 'layers',
							title: '直调 RPC 与客户端动作队列',
							text: '通过 weft.call 调用任意服务端 JSON-RPC 方法，并用 weft.client.queue 编排有序客户端操作。',
						},
						{
							icon: 'sliders',
							title: '实时 GUI 设置与 Ghostty/Kitty/Alacritty 导入',
							text: '实时生效主题、Quick Terminal 快捷键、托盘图标与远程控制守卫，也可运行 weft import ghostty --apply 一键导入。',
						},
					],
					code: { lang: 'lua', code: luaSnippet },
				},
				{
					type: 'split',
					eyebrow: '自动化与 Agent',
					title: '面向开发者与 AI Agent 的 CLI 套件',
					text: '所有工作区操作均通过支持 --json 的 CLI 与 JSON-RPC 2.0 控制协议暴露。窗格内同步执行命令、安全排队提示词、多 Agent 收件箱协作并抓取终端画面。',
					items: [
						{
							icon: 'terminal',
							title: '窗格同步执行、模板与内置窗格',
							text: '使用 weft exec 获取精确退出码，weft recipe open 展开多窗格模板，weft browser/diff/view/markdown 打开内置分屏，weft config doctor 一键体检。',
						},
						{
							icon: 'activity',
							title: '提示词队列、Agent 收件箱与事件流',
							text: '通过 weft send --submit 排队发送指令、weft agent message/inbox 跨窗格传信，并用 weft events 与 weft wait 订阅状态跃迁。',
						},
						{
							icon: 'bell-ring',
							title: '一键装配 Hook 与 Agent Skill',
							text: '运行 weft agent hooks install all 安装 Claude/Codex/Gemini 原生 Hook，运行 weft skill setup 注入 CLI 指南。',
						},
					],
					code: { lang: 'bash', code: cliSnippet },
				},
				{
					type: 'cards',
					eyebrow: '全平台覆盖',
					title: '六个平台，同一套代码',
					text: '依托 NSGo 原生 UI 引擎与纯 Go 传输层，任意设备都能接入同一个持久化 Weft 服务端。',
					columns: 3,
					items: [
						{ icon: 'laptop', title: 'macOS', text: '原生支持 Apple Silicon 与 Intel，支持 Unix Socket、OpenSSH stdio 与默认 7502 端口扫码配对。' },
						{ icon: 'app-window', title: 'Windows', text: '原生 Windows 图形界面与 CLI，纯 Go 零 cgo 编译，支持 OpenSSH stdio 与 WebSocket 配对。' },
						{ icon: 'terminal', title: 'Linux', text: '原生桌面端与无头 weft server 守护进程，支持 Unix Socket、TCP、WebSocket 与 OpenSSH stdio。' },
						{ icon: 'smartphone', title: 'iOS', text: '扫码配对 WebSocket 客户端，内置自动重连、一键 Agent 审批栏、命令片段、快速选取与触控按键栏。' },
						{ icon: 'blocks', title: 'Android', text: '纯 Go arm64 WebSocket 客户端，支持扫码配对与 ws:// 直连、快捷工具条及实时状态徽章。' },
						{ icon: 'globe', title: 'Web / WASM', text: '在浏览器中运行 Weft 客户端，通过 WebSocket 实时同步终端画面。' },
					],
				},
				{
					type: 'end',
					logo: './src/assets/logo.svg',
					title: '用 Weft 开启持久化终端工作流',
					text: '几分钟内启动持久化服务端、打开原生客户端，并完成 Lua 配置与 AI 编程 Agent 接入。',
					actions: [
						{ label: '快速开始', href: 'docs/quick-start/', variant: 'primary', icon: 'rocket' },
						{ label: 'GitHub', href: repo, variant: 'secondary', icon: 'github' },
					],
				},
			],
		},
	},
});
