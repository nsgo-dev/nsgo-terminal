package i18n

import (
	"reflect"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// Lang identifies a supported UI language.
type Lang string

const (
	LangAuto Lang = "auto"
	LangEN   Lang = "en"
	LangZH   Lang = "zh"
)

// Strings holds all user-facing UI labels for Weft Terminal.
type Strings struct {
	AppName string

	// Sidebar & Hosts
	LocalHost      string
	Connected      string
	Disconnected   string
	AddHost        string
	Sessions       string
	Activity       string
	FilterHint     string
	NewSession     string
	NewTab         string
	Settings       string
	SortBySession  string
	SortByPriority string
	NoActivity     string
	Rename         string
	Mute           string
	Unmute         string
	MarkUnread     string
	Close          string

	// Toolbar & Workspace
	ToggleSidebar   string
	SplitRight      string
	SplitDown       string
	ZoomPane        string
	UnzoomPane      string
	Zoomed          string
	NewFloatingPane string
	FloatPane       string
	Minimize        string
	Restore         string
	BalanceSplits   string
	CommandPalette  string
	NoPanes         string
	CopyMode        string
	CopyModeVisual  string
	CopyModeLine    string
	Yank            string
	Exited          string
	Restart         string

	// Find bar
	FindPlaceholder string
	FindNoMatches   string
	FindPrev        string
	FindNext        string

	// Status badges
	StatusIdle    string
	StatusWorking string
	StatusBlocked string
	StatusError   string
	StatusDone    string

	// Command Palette
	PalettePlaceholder string
	GroupSessions      string
	GroupTabs          string
	GroupPanes         string
	GroupActions       string
	GroupThemes        string
	NoResults          string

	// Settings categories
	CatInterface     string
	CatThemes        string
	CatTerminal      string
	CatNotifications string
	CatHosts         string
	CatKeybindings   string

	// Settings labels
	ColorScheme         string
	SchemeSystem        string
	SchemeDark          string
	SchemeLight         string
	LightTheme          string
	DarkTheme           string
	TintWithTheme       string
	ThemeSearch         string
	PanePaddingX        string
	PanePaddingY        string
	FillPaddingProgram  string
	ActivePaneBorder    string
	InactivePaneDimming string
	PaneHeaders         string
	HeaderAuto          string
	HeaderAlways        string
	HeaderNever         string
	AutobalanceSplits   string
	CompactToolbar      string
	Language            string
	FontFamily          string
	FontSize            string
	CursorStyle         string
	CursorBlock         string
	CursorBar           string
	CursorUnderline     string
	CursorBlink         string
	MinimumContrast     string
	OptionAsMeta        string
	ClipboardRead       string
	ClipboardWrite      string
	NoLinkHighlight     string
	ScrollbackMB        string
	ShowTabActivity     string
	SystemNotifications string
	HostName            string
	HostAddress         string
	Connect             string
	Disconnect          string
	Remove              string
	ConfigPath          string
	ConfigGeneration    string
	ConfigHash          string
	ReloadConfig        string
	KeyColumn           string
	ActionColumn        string
	ModeColumn          string

	// Key HUD & Mode
	ModePrefix    string
	ChordPrefix   string
	CancelHint    string
	ConfigReloaded string
	CopiedText    string

	// Menus
	MenuFile        string
	MenuEdit        string
	MenuView        string
	MenuPane        string
	MenuWindow      string
	MenuHelp        string
	MenuNewWindow   string
	MenuClear       string
	MenuReset       string
	MenuFind        string
	MenuFontInc     string
	MenuFontDec     string
	MenuFontReset   string
	MenuUndoClose   string
	MenuPrevPrompt  string
	MenuNextPrompt  string
	MenuToggleTheme string
	MenuCopy        string
	MenuPaste       string
	MenuSelectAll   string
	MenuQuit        string

	// Desktop QR Pairing & Mobile Pairing Hub
	PairDevice        string
	PairMobileDevice  string
	PairWithQR        string
	ScanQRCode        string
	PairManually      string
	WaitingForScan    string
	ConfirmPairing    string
	Approve           string
	Reject            string
	VerificationCode  string
	PairingLink       string
	CopyLink          string
	Copied            string
	PairedDevices     string
	NoPairedDevices   string
	RevokeDevice      string
	ConnectedTo       string
	MobileTabTerminal string
	MobileTabSessions string
	MobileTabDevices  string
	EnterLinkOrHost   string
	EnterSixDigitCode string
	PairRequestFrom   string
	PairingApproved   string
	PairingRejected   string
	LANServerAddress  string
	ScanHint          string
	PairingExpired    string
	RegenerateQR      string
	DemoShell         string

	// Mainstream flagship terminal features
	Snippets            string
	GroupSnippets       string
	GroupLayouts        string
	NewSnippet          string
	SnippetTitle        string
	SnippetCommand      string
	SnippetTag          string
	SnippetAutoRun      string
	SnippetInsertOnly   string
	RunNow              string
	InsertCmd           string
	SaveSnippet         string
	SearchSnippets      string
	NoSnippets          string
	QuickSelect         string
	QuickSelectHint     string
	NoQuickSelect       string
	OpenURL             string
	Inspector           string
	TerminalDimensions  string
	WorkingDirectory    string
	RevealInFinder      string
	CopyScrollback      string
	ExportTranscript    string
	TranscriptExported  string
	BroadcastInput      string
	BroadcastActive     string
	BroadcastPlaceholder string
	StopBroadcast       string
	ReadOnlyLock        string
	ReadOnlyUnlock      string
	PaneLockedBadge     string
	PaneLockedNotice    string
	SwapNextPane        string
	SwapPrevPane        string
	DuplicateTab        string
	TabColor            string
	ColorNone           string
	LayoutPresets       string
	LayoutTwoCols       string
	LayoutMainStack     string
	LayoutGrid2x2       string
	LayoutThreeCols     string
	ShowStatusBar       string
	DropToInsertPath    string
	ExtractedLinks      string

	// Agents, approvals, reconnect & polish
	CatAgents          string
	InstallHooks       string
	InstallAllHooks    string
	UninstallHooks     string
	HooksInstalled     string
	HooksNotInstalled  string
	ZeroConfigDetected string
	Deny               string
	Reconnect          string
	Reconnecting       string
	ConnectionLost     string
	TransparentBG      string
	TokenOptional      string
	ActiveOnly         string
	AllSessions        string
	Find               string
	Tools              string
	Expand             string
	Collapse           string
	Navigate           string
	Select             string
	Delete             string
	DirectConnect      string

	// Ports, Inspector, Special Panes & Palette localization
	Ports               string
	SessionTab          string
	HostLabel           string
	AgentLabel          string
	StatusLabel         string
	PaneIDLabel         string
	PromptQueue         string
	QueuePlaceholder    string
	QueueAction         string
	QueuedPrefix        string
	AgentInbox          string
	Clear               string
	NextUnread          string
	GitDiff             string
	Browser             string
	Recipes             string
	OpenBrowserSplit    string
	OpenDiffSplit       string
	SaveRecipe          string
	ToggleQuickTerminal string
	JumpNextUnread      string
	AgentsAndHooks      string
	Unstaged            string
	Staged              string
	LastCommit          string
	FloatLabel          string
	ColorBlue           string
	ColorPurple         string
	ColorGreen          string
	ColorAmber          string
	ColorRose           string
	ColorCyan           string
}

var en = Strings{
	AppName: "Weft",

	LocalHost:      "Local",
	Connected:      "Connected",
	Disconnected:   "Offline",
	AddHost:        "Add Host",
	Sessions:       "Sessions",
	Activity:       "Activity",
	FilterHint:     "Filter...",
	NewSession:     "New Session",
	NewTab:         "New Tab",
	Settings:       "Settings",
	SortBySession:  "Session",
	SortByPriority: "Priority",
	NoActivity:     "No active tasks",
	Rename:         "Rename",
	Mute:           "Mute",
	Unmute:         "Unmute",
	MarkUnread:     "Unread",
	Close:          "Close",

	ToggleSidebar:   "Toggle Sidebar",
	SplitRight:      "Split Right",
	SplitDown:       "Split Down",
	ZoomPane:        "Zoom Pane",
	UnzoomPane:      "Unzoom",
	Zoomed:          "ZOOMED",
	NewFloatingPane: "New Floating Pane",
	FloatPane:       "Float Pane",
	Minimize:        "Minimize",
	Restore:         "Restore",
	BalanceSplits:   "Balance Splits",
	CommandPalette:  "Command Palette",
	NoPanes:         "No open panes",
	CopyMode:        "COPY",
	CopyModeVisual:  "VISUAL",
	CopyModeLine:    "V-LINE",
	Yank:            "Yank",
	Exited:          "EXITED",
	Restart:         "Restart",

	FindPlaceholder: "Find...",
	FindNoMatches:   "0/0",
	FindPrev:        "Previous",
	FindNext:        "Next",

	StatusIdle:    "Idle",
	StatusWorking: "Working",
	StatusBlocked: "Blocked",
	StatusError:   "Error",
	StatusDone:    "Done",

	PalettePlaceholder: "Type a command, session, tab, or theme...",
	GroupSessions:      "Sessions",
	GroupTabs:          "Tabs",
	GroupPanes:         "Panes",
	GroupActions:       "Actions",
	GroupThemes:        "Themes",
	NoResults:          "No matches",

	CatInterface:     "Interface",
	CatThemes:        "Themes",
	CatTerminal:      "Terminal",
	CatNotifications: "Notifications",
	CatHosts:         "Hosts",
	CatKeybindings:   "Keybindings",

	ColorScheme:         "Appearance",
	SchemeSystem:        "System",
	SchemeDark:          "Dark",
	SchemeLight:         "Light",
	LightTheme:          "Light Theme",
	DarkTheme:           "Dark Theme",
	TintWithTheme:       "Tint Chrome",
	ThemeSearch:         "Search Ghostty themes...",
	PanePaddingX:        "Horizontal Padding",
	PanePaddingY:        "Vertical Padding",
	FillPaddingProgram:  "Extend Program Background",
	ActivePaneBorder:    "Active Pane Border",
	InactivePaneDimming: "Dim Inactive Panes",
	PaneHeaders:         "Pane Headers",
	HeaderAuto:          "Auto",
	HeaderAlways:        "Always",
	HeaderNever:         "Never",
	AutobalanceSplits:   "Auto-Balance Splits",
	CompactToolbar:      "Compact Toolbar",
	Language:            "Language",
	FontFamily:          "Font Family",
	FontSize:            "Font Size",
	CursorStyle:         "Cursor Style",
	CursorBlock:         "Block",
	CursorBar:           "Bar",
	CursorUnderline:     "Underline",
	CursorBlink:         "Cursor Blink",
	MinimumContrast:     "Minimum Contrast",
	OptionAsMeta:        "Option as Meta",
	ClipboardRead:       "Allow Clipboard Read",
	ClipboardWrite:      "Allow Clipboard Write",
	NoLinkHighlight:     "Disable Link Highlight",
	ScrollbackMB:        "Scrollback (MB)",
	ShowTabActivity:     "Tab Activity",
	SystemNotifications: "System Notifications",
	HostName:            "Name",
	HostAddress:         "Address (unix://, tcp://, ws://, ssh://)",
	Connect:             "Connect",
	Disconnect:          "Disconnect",
	Remove:              "Remove",
	ConfigPath:          "Config",
	ConfigGeneration:    "Generation",
	ConfigHash:          "Hash",
	ReloadConfig:        "Reload Config",
	KeyColumn:           "Key",
	ActionColumn:        "Action",
	ModeColumn:          "Mode",

	ModePrefix:     "MODE",
	ChordPrefix:    "CHORD",
	CancelHint:     "esc cancel",
	ConfigReloaded: "Config reloaded",
	CopiedText:     "Copied to clipboard",

	MenuFile:        "File",
	MenuEdit:        "Edit",
	MenuView:        "View",
	MenuPane:        "Pane",
	MenuWindow:      "Window",
	MenuHelp:        "Help",
	MenuNewWindow:   "New Window",
	MenuClear:       "Clear Screen",
	MenuReset:       "Reset Terminal",
	MenuFind:        "Find",
	MenuFontInc:     "Increase Font Size",
	MenuFontDec:     "Decrease Font Size",
	MenuFontReset:   "Reset Font Size",
	MenuUndoClose:   "Undo Close",
	MenuPrevPrompt:  "Previous Prompt",
	MenuNextPrompt:  "Next Prompt",
	MenuToggleTheme: "Switch Appearance",
	MenuCopy:        "Copy",
	MenuPaste:       "Paste",
	MenuSelectAll:   "Select All",
	MenuQuit:        "Quit Weft",

	PairDevice:        "Pair Device",
	PairMobileDevice:  "Pair Mobile Device",
	PairWithQR:        "Pair with QR Code",
	ScanQRCode:        "Scan QR Code",
	PairManually:      "Pair Manually",
	WaitingForScan:    "Waiting for phone to scan...",
	ConfirmPairing:    "Confirm Pairing",
	Approve:           "Approve",
	Reject:            "Reject",
	VerificationCode:  "Verification Code",
	PairingLink:       "Pairing Link",
	CopyLink:          "Copy Link",
	Copied:            "Copied",
	PairedDevices:     "Paired Devices",
	NoPairedDevices:   "No paired devices",
	RevokeDevice:      "Revoke",
	ConnectedTo:       "Connected to",
	MobileTabTerminal: "Terminal",
	MobileTabSessions: "Sessions",
	MobileTabDevices:  "Devices",
	EnterLinkOrHost:   "Pairing link or host address",
	EnterSixDigitCode: "6-digit verification code",
	PairRequestFrom:   "Pairing request from",
	PairingApproved:   "Device paired",
	PairingRejected:   "Pairing declined",
	LANServerAddress:  "LAN Server",
	ScanHint:          "Point your phone camera at this QR code or open Weft to scan.",
	PairingExpired:    "QR code expired",
	RegenerateQR:      "Refresh QR",
	DemoShell:         "Demo Shell",

	Snippets:             "Snippets",
	GroupSnippets:        "Snippets",
	GroupLayouts:         "Layouts",
	NewSnippet:           "New Snippet",
	SnippetTitle:         "Title",
	SnippetCommand:       "Command",
	SnippetTag:           "Tag (git, ops, dev…)",
	SnippetAutoRun:       "Run immediately",
	SnippetInsertOnly:    "Insert only",
	RunNow:               "Run",
	InsertCmd:            "Insert",
	SaveSnippet:          "Save",
	SearchSnippets:       "Search snippets & workflows...",
	NoSnippets:           "No matching snippets",
	QuickSelect:          "Quick Select",
	QuickSelectHint:      "Press hint key or click to copy",
	NoQuickSelect:        "No URLs, paths, or SHAs in recent output",
	OpenURL:              "Open",
	Inspector:            "Inspector",
	TerminalDimensions:   "Dimensions",
	WorkingDirectory:     "Working Directory",
	RevealInFinder:       "Reveal",
	CopyScrollback:       "Copy Scrollback",
	ExportTranscript:     "Export .txt",
	TranscriptExported:   "Transcript saved",
	BroadcastInput:       "Broadcast Input",
	BroadcastActive:      "BROADCAST",
	BroadcastPlaceholder: "Broadcast command to all unlocked panes in this tab...",
	StopBroadcast:        "Stop",
	ReadOnlyLock:         "Lock Pane (Read-Only)",
	ReadOnlyUnlock:       "Unlock Pane",
	PaneLockedBadge:      "Locked",
	PaneLockedNotice:     "Pane is read-only — unlock to send input",
	SwapNextPane:         "Swap with Next Pane",
	SwapPrevPane:         "Swap with Previous Pane",
	DuplicateTab:         "Duplicate Tab",
	TabColor:             "Color Tag",
	ColorNone:            "None",
	LayoutPresets:        "Layout Presets",
	LayoutTwoCols:        "2 Columns",
	LayoutMainStack:      "Main + Stack",
	LayoutGrid2x2:        "2×2 Grid",
	LayoutThreeCols:      "3 Columns",
	ShowStatusBar:        "Status Bar",
	DropToInsertPath:     "Drop to insert quoted path",
	ExtractedLinks:       "Detected Links & Paths",

	CatAgents:          "Agents",
	InstallHooks:       "Install Hooks",
	InstallAllHooks:    "Install All",
	UninstallHooks:     "Remove",
	HooksInstalled:     "Hooks Active",
	HooksNotInstalled:  "Zero-Config",
	ZeroConfigDetected: "Zero-Config",
	Deny:               "Deny",
	Reconnect:          "Reconnect",
	Reconnecting:       "Reconnecting…",
	ConnectionLost:     "Connection lost",
	TransparentBG:      "Transparent Background",
	TokenOptional:      "Token (optional)",
	ActiveOnly:         "Active",
	AllSessions:        "All",
	Find:               "Find",
	Tools:              "Tools",
	Expand:             "Expand",
	Collapse:           "Collapse",
	Navigate:           "Navigate",
	Select:             "Select",
	Delete:             "Delete",
	DirectConnect:      "Direct Connect",

	Ports:               "PORTS",
	SessionTab:          "Session / Tab",
	HostLabel:           "Host",
	AgentLabel:          "Agent",
	StatusLabel:         "Status",
	PaneIDLabel:         "Pane ID",
	PromptQueue:         "Prompt Queue",
	QueuePlaceholder:    "Queue follow-up prompt...",
	QueueAction:         "Queue",
	QueuedPrefix:        "Queued",
	AgentInbox:          "Agent Inbox",
	Clear:               "Clear",
	NextUnread:          "Next Unread",
	GitDiff:             "Git Diff",
	Browser:             "Browser",
	Recipes:             "Recipes",
	OpenBrowserSplit:    "Open Built-in Browser Split",
	OpenDiffSplit:       "Open Live Git Diff Split",
	SaveRecipe:          "Save Current Layout as Recipe",
	ToggleQuickTerminal: "Toggle Quick Terminal",
	JumpNextUnread:      "Jump to Next Unread Agent",
	AgentsAndHooks:      "AI Coding Agents & Hooks…",
	Unstaged:            "Unstaged",
	Staged:              "Staged",
	LastCommit:          "Last Commit",
	FloatLabel:          "Float",
	ColorBlue:           "Blue",
	ColorPurple:         "Purple",
	ColorGreen:          "Green",
	ColorAmber:          "Amber",
	ColorRose:           "Rose",
	ColorCyan:           "Cyan",
}

var zh = Strings{
	AppName: "Weft",

	LocalHost:      "本机",
	Connected:      "已连接",
	Disconnected:   "离线",
	AddHost:        "添加主机",
	Sessions:       "会话",
	Activity:       "活动",
	FilterHint:     "筛选...",
	NewSession:     "新建会话",
	NewTab:         "新建标签",
	Settings:       "设置",
	SortBySession:  "按会话",
	SortByPriority: "按优先级",
	NoActivity:     "暂无活动任务",
	Rename:         "重命名",
	Mute:           "静音",
	Unmute:         "取消静音",
	MarkUnread:     "标为未读",
	Close:          "关闭",

	ToggleSidebar:   "切换侧边栏",
	SplitRight:      "向右分屏",
	SplitDown:       "向下分屏",
	ZoomPane:        "放大窗格",
	UnzoomPane:      "还原窗格",
	Zoomed:          "已放大",
	NewFloatingPane: "新建浮动窗格",
	FloatPane:       "浮动窗格",
	Minimize:        "最小化",
	Restore:         "还原",
	BalanceSplits:   "均衡分屏",
	CommandPalette:  "命令面板",
	NoPanes:         "无打开窗格",
	CopyMode:        "复制模式",
	CopyModeVisual:  "可视选择",
	CopyModeLine:    "行选择",
	Yank:            "复制",
	Exited:          "已退出",
	Restart:         "重新启动",

	FindPlaceholder: "查找...",
	FindNoMatches:   "0/0",
	FindPrev:        "上一个",
	FindNext:        "下一个",

	StatusIdle:    "空闲",
	StatusWorking: "运行中",
	StatusBlocked: "等待中",
	StatusError:   "错误",
	StatusDone:    "完成",

	PalettePlaceholder: "搜索命令、会话、标签或主题...",
	GroupSessions:      "会话",
	GroupTabs:          "标签",
	GroupPanes:         "窗格",
	GroupActions:       "操作",
	GroupThemes:        "主题",
	NoResults:          "无匹配项",

	CatInterface:     "界面",
	CatThemes:        "主题",
	CatTerminal:      "终端",
	CatNotifications: "通知",
	CatHosts:         "主机",
	CatKeybindings:   "快捷键",

	ColorScheme:         "外观模式",
	SchemeSystem:        "跟随系统",
	SchemeDark:          "深色",
	SchemeLight:         "浅色",
	LightTheme:          "浅色主题",
	DarkTheme:           "深色主题",
	TintWithTheme:       "界面随主题着色",
	ThemeSearch:         "搜索 Ghostty 主题...",
	PanePaddingX:        "水平内边距",
	PanePaddingY:        "垂直内边距",
	FillPaddingProgram:  "延展程序背景色",
	ActivePaneBorder:    "焦点窗格边框",
	InactivePaneDimming: "非焦点窗格暗化",
	PaneHeaders:         "窗格标题栏",
	HeaderAuto:          "自动",
	HeaderAlways:        "始终",
	HeaderNever:         "隐藏",
	AutobalanceSplits:   "分屏自动均衡",
	CompactToolbar:      "紧凑工具栏",
	Language:            "语言",
	FontFamily:          "字体",
	FontSize:            "字号",
	CursorStyle:         "光标样式",
	CursorBlock:         "块状",
	CursorBar:           "竖线",
	CursorUnderline:     "下划线",
	CursorBlink:         "光标闪烁",
	MinimumContrast:     "最小对比度",
	OptionAsMeta:        "Option 作为 Meta",
	ClipboardRead:       "允许读取剪贴板",
	ClipboardWrite:      "允许写入剪贴板",
	NoLinkHighlight:     "禁用链接高亮",
	ScrollbackMB:        "回滚缓冲 (MB)",
	ShowTabActivity:     "标签活动指示",
	SystemNotifications: "系统通知",
	HostName:            "名称",
	HostAddress:         "地址 (unix://, tcp://, ws://, ssh://)",
	Connect:             "连接",
	Disconnect:          "断开",
	Remove:              "移除",
	ConfigPath:          "配置文件",
	ConfigGeneration:    "版本代次",
	ConfigHash:          "校验哈希",
	ReloadConfig:        "重载配置",
	KeyColumn:           "快捷键",
	ActionColumn:        "动作",
	ModeColumn:          "模式",

	ModePrefix:     "模式",
	ChordPrefix:    "组合键",
	CancelHint:     "esc 取消",
	ConfigReloaded: "配置已重载",
	CopiedText:     "已复制到剪贴板",

	MenuFile:        "文件",
	MenuEdit:        "编辑",
	MenuView:        "视图",
	MenuPane:        "窗格",
	MenuWindow:      "窗口",
	MenuHelp:        "帮助",
	MenuNewWindow:   "新建窗口",
	MenuClear:       "清屏",
	MenuReset:       "重置终端",
	MenuFind:        "查找",
	MenuFontInc:     "增大字号",
	MenuFontDec:     "减小字号",
	MenuFontReset:   "重置字号",
	MenuUndoClose:   "撤销关闭",
	MenuPrevPrompt:  "上一个提示符",
	MenuNextPrompt:  "下一个提示符",
	MenuToggleTheme: "切换外观",
	MenuCopy:        "复制",
	MenuPaste:       "粘贴",
	MenuSelectAll:   "全选",
	MenuQuit:        "退出 Weft",

	PairDevice:        "配对设备",
	PairMobileDevice:  "配对移动设备",
	PairWithQR:        "扫码配对",
	ScanQRCode:        "扫描二维码",
	PairManually:      "手动配对",
	WaitingForScan:    "等待手机扫码...",
	ConfirmPairing:    "确认配对",
	Approve:           "允许",
	Reject:            "拒绝",
	VerificationCode:  "验证码",
	PairingLink:       "配对链接",
	CopyLink:          "复制链接",
	Copied:            "已复制",
	PairedDevices:     "已配对设备",
	NoPairedDevices:   "暂无已配对设备",
	RevokeDevice:      "移除授权",
	ConnectedTo:       "已连接到",
	MobileTabTerminal: "终端",
	MobileTabSessions: "会话",
	MobileTabDevices:  "设备",
	EnterLinkOrHost:   "输入配对链接或主机地址",
	EnterSixDigitCode: "6 位验证码",
	PairRequestFrom:   "来自以下设备的配对请求",
	PairingApproved:   "配对成功",
	PairingRejected:   "已拒绝配对",
	LANServerAddress:  "局域网地址",
	ScanHint:          "使用手机相机或 Weft 移动端扫描此二维码。",
	PairingExpired:    "二维码已过期",
	RegenerateQR:      "刷新二维码",
	DemoShell:         "演示终端",

	Snippets:             "命令片段",
	GroupSnippets:        "命令片段",
	GroupLayouts:         "布局预设",
	NewSnippet:           "新建片段",
	SnippetTitle:         "标题",
	SnippetCommand:       "命令内容",
	SnippetTag:           "标签 (git, ops, dev…)",
	SnippetAutoRun:       "立即执行",
	SnippetInsertOnly:    "仅插入",
	RunNow:               "执行",
	InsertCmd:            "插入",
	SaveSnippet:          "保存",
	SearchSnippets:       "搜索命令片段与工作流...",
	NoSnippets:           "没有匹配的命令片段",
	QuickSelect:          "快选链接与路径",
	QuickSelectHint:      "按提示键或点击即可复制",
	NoQuickSelect:        "最近输出中未检测到链接、路径或提交哈希",
	OpenURL:              "打开",
	Inspector:            "终端检视器",
	TerminalDimensions:   "网格尺寸",
	WorkingDirectory:     "工作目录",
	RevealInFinder:       "在访达中显示",
	CopyScrollback:       "复制全部输出",
	ExportTranscript:     "导出 .txt 日志",
	TranscriptExported:   "已导出终端日志",
	BroadcastInput:       "多窗格广播输入",
	BroadcastActive:      "广播中",
	BroadcastPlaceholder: "输入命令并回车，同步发送到当前标签所有未锁定窗格...",
	StopBroadcast:        "停止",
	ReadOnlyLock:         "锁定窗格（只读）",
	ReadOnlyUnlock:       "解锁窗格",
	PaneLockedBadge:      "已锁定",
	PaneLockedNotice:     "当前窗格已只读锁定，请先解锁再输入",
	SwapNextPane:         "与下一窗格互换",
	SwapPrevPane:         "与上一窗格互换",
	DuplicateTab:         "复制标签",
	TabColor:             "颜色标签",
	ColorNone:            "无颜色",
	LayoutPresets:        "布局预设",
	LayoutTwoCols:        "双列平分",
	LayoutMainStack:      "主次堆叠",
	LayoutGrid2x2:        "四宫格 2×2",
	LayoutThreeCols:      "三列并排",
	ShowStatusBar:        "底部状态条",
	DropToInsertPath:     "松开以插入转义路径",
	ExtractedLinks:       "检测到的链接与路径",

	CatAgents:          "Agent 集成",
	InstallHooks:       "安装 Hook",
	InstallAllHooks:    "全部安装",
	UninstallHooks:     "移除",
	HooksInstalled:     "已安装 Hook",
	HooksNotInstalled:  "零配置识别",
	ZeroConfigDetected: "零配置识别",
	Deny:               "拒绝",
	Reconnect:          "重新连接",
	Reconnecting:       "正在重连…",
	ConnectionLost:     "连接已断开",
	TransparentBG:      "透明背景（毛玻璃）",
	TokenOptional:      "令牌（可选）",
	ActiveOnly:         "仅活跃",
	AllSessions:        "全部",
	Find:               "查找",
	Tools:              "工具",
	Expand:             "展开",
	Collapse:           "收起",
	Navigate:           "选择",
	Select:             "确认",
	Delete:             "删除",
	DirectConnect:      "直连服务器",

	Ports:               "端口",
	SessionTab:          "会话 / 标签",
	HostLabel:           "主机",
	AgentLabel:          "Agent",
	StatusLabel:         "状态",
	PaneIDLabel:         "窗格 ID",
	PromptQueue:         "提示词队列",
	QueuePlaceholder:    "输入待发送的后续指令...",
	QueueAction:         "入队",
	QueuedPrefix:        "队列",
	AgentInbox:          "Agent 收件箱",
	Clear:               "清空",
	NextUnread:          "下一条未读",
	GitDiff:             "Git 差异",
	Browser:             "浏览器",
	Recipes:             "工作区模板",
	OpenBrowserSplit:    "打开内置浏览器分屏",
	OpenDiffSplit:       "打开实时 Git 差异分屏",
	SaveRecipe:          "将当前布局保存为模板",
	ToggleQuickTerminal: "切换快捷终端",
	JumpNextUnread:      "跳转到下一条未读 Agent",
	AgentsAndHooks:      "AI 编程 Agent 与 Hook…",
	Unstaged:            "未暂存",
	Staged:              "已暂存",
	LastCommit:          "最近提交",
	FloatLabel:          "浮动",
	ColorBlue:           "蓝色",
	ColorPurple:         "紫色",
	ColorGreen:          "绿色",
	ColorAmber:          "琥珀",
	ColorRose:           "玫红",
	ColorCyan:           "青色",
}

// Resolve returns the localized Strings for override or the active scope locale.
func Resolve(cx *core.Scope, override Lang) Strings {
	switch override {
	case LangZH:
		return zh
	case LangEN:
		return en
	}
	if cx != nil {
		loc := strings.ToLower(cx.Env().Locale())
		if strings.HasPrefix(loc, "zh") {
			return zh
		}
	}
	return en
}

// WithAppName returns s with the product called name.
func WithAppName(s Strings, name string) Strings {
	if name == "Weft" {
		return s
	}
	v := reflect.ValueOf(&s).Elem()
	for i := range v.NumField() {
		if f := v.Field(i); f.Kind() == reflect.String {
			f.SetString(strings.ReplaceAll(f.String(), "Weft", name))
		}
	}
	return s
}
