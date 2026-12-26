---
title: Mobile & QR Pairing
description: Pair iOS or Android with your desktop Weft server over WebSocket via QR codes, 6-digit verification, auto-reconnect, one-tap agent approval, and touch controls.
---

Weft extends your persistent desktop terminal sessions to **iOS** and **Android** over WebSockets (`ws://` / `wss://`). Pair your phone with your workstation in seconds over your local network or Tailscale, reattach automatically across network switches, and monitor or approve AI coding agents from anywhere.

## How Pairing Works

Desktop-to-mobile pairing uses a short-lived pairing session backed by a **6-digit verification code** and **per-device bearer tokens**:

1. Desktop Weft starts or reuses its embedded WebSocket listener (default port **`7502`**, `0.0.0.0:7502`) and opens a temporary pairing session bound to your LAN or Tailscale address.
2. Desktop displays a high-contrast QR code encoding a `weft://pair?...` deep link (or prints it in the terminal via `weft pair open`).
3. Your phone scans the QR code using the system camera or Weft's in-app QR scanner.
4. Both screens display the same **6-digit verification code**. Once you click **Approve** on desktop (or run `weft pair confirm`), the server mints a dedicated revocable bearer token for that phone and saves it on the device.

:::note[Short-Lived Pairing Window]
Pairing QR codes expire automatically (default 5 minutes). If a code expires before you scan it, click **Refresh QR** in the desktop modal or run `weft pair open` again to generate a fresh challenge. Do the same after 10 wrong verification codes; the QR code keeps working.
:::

## Step 1: Open Pairing on Desktop

### From the Native Desktop App

1. Open **Weft** on macOS, Linux, or Windows.
2. Click the **Pair** button in the top toolbar, open **Settings → Devices**, or invoke **Pair Mobile Device** from the Command Palette (`Cmd/Ctrl+K`).
3. Weft listens on port `7502` by default (configurable via `--ws`) and displays the scannable QR code and copyable `weft://pair?...` URI.

### From the CLI

On headless Linux workstations or over SSH:

```bash
# Open a pairing window and print a terminal QR code + pairing URI
weft pair open --ttl 5m

# Approve or reject a pending request from the terminal
weft pair status
weft pair confirm
```

## Step 2: Connect on iOS & Android

Switch to the **Devices** tab in the mobile app (or scan directly with your system camera):

- **Native Camera Deep Link**: Point your iPhone or Android camera at the desktop QR code and tap the `weft://pair?...` banner to jump straight into pairing confirmation.
- **In-App QR Scanner**: Open **Devices → Scan QR Code** and frame the desktop QR code.
- **Manual Pairing**: Paste a `weft://pair?...` URI, or enter your server address plus the 6-digit pairing code.
- **Direct `ws://` / `wss://` + Token Connect**: Enter a `ws://` or `wss://` server URL in the address field and paste the server's static bearer token instead of a 6-digit code to connect directly and save the host.

## Step 3: Verify & Approve

1. Desktop Weft shows the incoming request with the device name and **6-digit verification code**.
2. Verify the code matches the one displayed on your phone.
3. Click **Approve** (or **Reject** to cancel).

Once approved, the phone stores the host under **Paired Devices** and mirrors your active sessions and panes immediately.

## Managing & Revoking Paired Devices

Each paired phone receives its own revocable bearer token—revoking one device never affects your other phones or desktop sessions.

### From Desktop Settings

Open **Settings → Devices** to view paired devices, open a new QR pairing window, or click **Revoke** next to any device.

### From the CLI

```bash
# List paired devices and their IDs
weft pair ls

# Revoke a device token and disconnect its active WebSocket sessions immediately
weft pair remove <device-id>
```

## LAN, Tailscale & Auto-Reconnect

Mobile clients connect over pure-Go WebSockets (`ws://` / `wss://`) with zero cgo:

- **Local Network (LAN)**: Desktop advertises your workstation's reachable IPv4 address on port `7502`. iOS declares `NSLocalNetworkUsageDescription` and `NSAllowsLocalNetworking`; Android configures `INTERNET` and cleartext LAN access in `nsgo.yaml`.
- **Tailscale / WireGuard**: Run Tailscale on both your workstation and phone to attach over cellular or remote Wi-Fi without exposing ports to the public internet.
- **Auto-Reconnect & Reconnect Banner**: If your connection drops while switching between Wi-Fi and cellular or waking from background, Weft automatically retries in the background and shows a **Connection lost · Reconnecting** banner at the top of the terminal with a one-tap **Reconnect** button for immediate recovery.

## Mobile Terminal Controls & Power Features

The mobile shell (`Terminal`, `Sessions`, and `Devices` tabs) brings full desktop terminal productivity to touch screens:

- **One-Tap AI Agent Approval Quick-Reply Bar**: Whenever the active pane enters `blocked` status (waiting on an agent permission or confirmation prompt), a quick-reply bar appears directly above the terminal with one-tap **`Approve (y)`**, **`Deny (n)`**, **`Enter`**, **`Esc`**, and **`Ctrl+C`** buttons.
- **Touch Key Bar**: An accessory bar above the soft keyboard provides direct access to `Esc`, `Tab`, `Ctrl`, `Alt`, arrow keys, `Ctrl+C`, and common terminal modifiers without switching keyboard layouts.
- **Mobile Find**: Tap the search icon in the terminal top bar to search the live terminal and scrollback buffer with match navigation.
- **Power Tools Strip**: Tap the wrench icon to toggle an inline action strip with **Split Right**, **Split Down**, **Close**, **Clear**, **Reset**, **Read-Only** lock, **Copy Mode**, and **`A−` / `A+`** font scaling.
- **Full-Screen Native Snippets**: Tap the bookmark icon to open a full-screen mobile Snippets sheet with search, **Tags**, an **Auto-Run** toggle (execute immediately vs. insert into prompt), quick creation, and **Delete**.
- **Quick-Select**: Tap the link icon to extract and pick URLs, file paths, hashes, or IPs from the terminal screen without fighting touch text selection.
- **Sessions Active-Only Filter & Pane Switcher**: Filter the **Sessions** tab to **Active Only** panes (showing live `Working`, `Blocked`, `Done`, and `Error` agent badges), create new sessions or tabs, and jump between split panes via the horizontal pane pills above the terminal.
