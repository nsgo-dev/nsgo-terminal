import { createSignal, For } from 'solid-js';
import type { Lang } from 'nsgo-website/config';

type Palette = 'mocha' | 'tokyo' | 'dracula' | 'light';
type AgentState = 'working' | 'blocked' | 'done' | 'idle';

interface HeroLine {
	prompt?: boolean;
	cls: string;
	text: string;
}

interface HeroTab {
	id: string;
	label: string;
	host: string;
	blockId: string;
	cwd: string;
	state: AgentState;
	statusText: { en: string; zh: string };
	lines: HeroLine[];
}

const TABS: HeroTab[] = [
	{
		id: 'claude',
		label: '1: claude',
		host: 'unix://weft.sock',
		blockId: 'blk_01j9',
		cwd: '~/nsgo-terminal',
		state: 'working',
		statusText: { en: 'working · OSC 7501', zh: '运行中 · OSC 7501' },
		lines: [
			{ prompt: true, cls: 'weft-cmd', text: 'weft new api-refactor && weft split --split=right' },
			{ cls: 'weft-dim', text: 'session:01a2f8  window:01a2f9  block:01j9 (80x24)' },
			{ prompt: true, cls: 'weft-cmd', text: 'claude "wire MirrorConn over WebSocket"' },
			{ cls: 'weft-cyan', text: '● OSC 7501  state=working  "updating pkg/client/mirror.go"' },
			{ cls: 'weft-out', text: '  ✓ implemented ResizePixels + FramePing/Pong' },
			{ cls: 'weft-ok', text: '  PASS  pkg/client   (0.31s, -race, js/wasm ok)' },
			{ cls: 'weft-ok', text: '  PASS  pkg/server   (0.44s, real PTY mirror ok)' },
			{ cls: 'weft-purple', text: '  ↻ mirror delta: 142 bytes -> 3 attached clients' },
		],
	},
	{
		id: 'cli',
		label: '2: weft cli',
		host: 'unix://weft.sock',
		blockId: 'blk_01ja',
		cwd: '~/nsgo-terminal',
		state: 'done',
		statusText: { en: 'done · exit 0', zh: '已完成 · 退出码 0' },
		lines: [
			{ prompt: true, cls: 'weft-cmd', text: 'weft run --wait -- go test -race ./pkg/...' },
			{ cls: 'weft-ok', text: 'ok  .../pkg/protocol   0.11s' },
			{ cls: 'weft-ok', text: 'ok  .../pkg/layout     0.14s' },
			{ cls: 'weft-ok', text: 'ok  .../pkg/osc        0.08s' },
			{ cls: 'weft-ok', text: 'ok  .../pkg/config     0.22s' },
			{ cls: 'weft-ok', text: 'ok  .../pkg/cli        0.39s' },
			{ cls: 'weft-cyan', text: '● OSC 7501  state=done  duration=0.94s  exit=0' },
		],
	},
	{
		id: 'remote',
		label: '3: ssh://prod',
		host: 'ssh://build-01',
		blockId: 'blk_04f2',
		cwd: '/srv/releases',
		state: 'blocked',
		statusText: { en: 'blocked · needs input', zh: '阻塞 · 等待确认' },
		lines: [
			{ prompt: true, cls: 'weft-cmd', text: 'weft -S prod forward -L 8080:127.0.0.1:8080' },
			{ cls: 'weft-ok', text: '✓ tunnel active  127.0.0.1:8080 -> prod:8080' },
			{ prompt: true, cls: 'weft-cmd', text: 'weft -S prod cp ./dist/weft.tar.gz prod:/srv/' },
			{ cls: 'weft-out', text: '  uploaded 14.2 MB over weft.data.bytes.v1 (0.4s)' },
			{ cls: 'weft-amber', text: '▲ OSC 7501  state=blocked  "Deploy v1.0.0? [y/N]"' },
			{ cls: 'weft-dim', text: '  OSC 777 notification delivered to macOS + iOS' },
		],
	},
];

const PALETTES: { id: Palette; label: string }[] = [
	{ id: 'mocha', label: 'Mocha' },
	{ id: 'tokyo', label: 'Tokyo' },
	{ id: 'dracula', label: 'Dracula' },
	{ id: 'light', label: 'Light' },
];

export default function TerminalHero(props: { lang: Lang }) {
	const isZh = () => props.lang === 'zh';
	const [tabIdx, setTabIdx] = createSignal(0);
	const [palette, setPalette] = createSignal<Palette>('mocha');

	const tab = () => TABS[tabIdx()] ?? TABS[0];

	return (
		<div class="weft-win" data-palette={palette()}>
			{/* macOS Window Chrome + Live Ghostty Theme Switcher */}
			<div class="weft-titlebar">
				<div class="weft-lights">
					<span class="weft-light red" aria-hidden="true" />
					<span class="weft-light yellow" aria-hidden="true" />
					<span class="weft-light green" aria-hidden="true" />
					<span class="weft-endpoint">weft · {tab().host}</span>
				</div>
				<div class="weft-pill-group" role="group" aria-label="Theme">
					<For each={PALETTES}>
						{(p) => (
							<button
								type="button"
								class={palette() === p.id ? 'weft-btn active' : 'weft-btn'}
								onClick={() => setPalette(p.id)}
							>
								{p.label}
							</button>
						)}
					</For>
				</div>
			</div>

			{/* Tab Strip + Live OSC 7501 Pill */}
			<div class="weft-tabs">
				<div class="weft-tab-list" role="tablist">
					<For each={TABS}>
						{(t, idx) => (
							<button
								type="button"
								role="tab"
								aria-selected={tabIdx() === idx() ? 'true' : 'false'}
								class={tabIdx() === idx() ? 'weft-tab active' : 'weft-tab'}
								onClick={() => setTabIdx(idx())}
							>
								<span class={`weft-dot ${t.state}`} aria-hidden="true" />
								<span>{t.label}</span>
							</button>
						)}
					</For>
				</div>
				<span class={`weft-badge ${tab().state}`}>
					<span class={`weft-dot ${tab().state}`} aria-hidden="true" />
					{isZh() ? tab().statusText.zh : tab().statusText.en}
				</span>
			</div>

			{/* Crisp ANSI Terminal Output */}
			<div class="weft-term-body">
				<For each={tab().lines}>
					{(line) => (
						<div class="weft-line">
							{line.prompt && <span class="weft-prompt">❯</span>}
							<span class={line.cls}>{line.text}</span>
						</div>
					)}
				</For>
				<div class="weft-line" style={{ 'margin-top': '4px' }}>
					<span class="weft-prompt">❯</span>
					<span class="weft-cursor" aria-hidden="true" />
				</div>
			</div>

			{/* Bottom Status Bar */}
			<div class="weft-statusbar">
				<div style={{ display: 'flex', 'align-items': 'center', gap: '8px' }}>
					<span class="weft-mode-tag">NORMAL</span>
					<span>{tab().blockId}</span>
					<span style={{ opacity: '0.65' }}>{tab().cwd}</span>
				</div>
				<div style={{ display: 'flex', 'align-items': 'center', gap: '10px' }}>
					<span>ctrl+a &gt; |</span>
					<span>libghostty-vt</span>
				</div>
			</div>
		</div>
	);
}
