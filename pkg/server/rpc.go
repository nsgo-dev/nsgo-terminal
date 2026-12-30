package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/client"
	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	"github.com/nsgo-dev/nsgo-terminal/pkg/sysinfo"
	segjson "github.com/segmentio/encoding/json"
)

func (s *Server) dispatchRPC(ctx context.Context, cc *clientConn, msg *protocol.Message) (any, error) {
	params, err := decodeParamsMap(msg.Params)
	if err != nil {
		return nil, err
	}

	// A TCP connection authenticates with the token in its first request.
	if err := s.authorize(cc, stringArg(params, "token")); err != nil {
		return nil, err
	}

	sessID := msg.SessionID
	if sessID == "" {
		sessID = stringArg(params, "session_id")
	}

	switch msg.Method {
	// --- Server & Config ---
	case client.MethodWhoAmI, "server.whoami":
		return s.rpcWhoAmI(cc), nil
	case client.MethodServerStatus:
		return s.Status(), nil
	case client.MethodServerPorts:
		return map[string]any{"ports": s.rpcServerPorts(sessID)}, nil
	case client.MethodServerVersion:
		return s.serverVersion(), nil
	case client.MethodServerStop:
		go func() {
			time.Sleep(15 * time.Millisecond)
			_ = s.Shutdown(context.Background())
		}()
		return map[string]any{"stopping": true}, nil
	case client.MethodConfigReload, "server.config_reload":
		return s.rpcConfigReload()

	// --- Device Pairing ---
	case client.MethodPairingOpen:
		return s.rpcPairingOpen(params)
	case client.MethodPairingStatus:
		return s.rpcPairingStatus(), nil
	case client.MethodPairingConfirm:
		return s.rpcPairingConfirm(params)
	case client.MethodPairingReject:
		return s.rpcPairingReject(params)
	case client.MethodPairingClose:
		return s.rpcPairingClose(), nil
	case client.MethodPairingList:
		return s.rpcPairingList(), nil
	case client.MethodPairingRemove:
		return s.rpcPairingRemove(params)

	// --- Session ---
	case client.MethodBootstrap, "session.bootstrap":
		return s.rpcBootstrap(cc, sessID, params)
	case client.MethodSessionList:
		s.mu.RLock()
		list := s.sessionSummariesLocked()
		s.mu.RUnlock()
		return list, nil
	case client.MethodSessionCreate:
		return s.rpcSessionCreate(params, cc)
	case client.MethodSessionDestroy:
		if err := s.destroySession(sessID, clientIDOf(cc)); err != nil {
			return nil, err
		}
		return map[string]any{"destroyed": sessID}, nil
	case client.MethodSessionView:
		return s.rpcSessionView(sessID, cc)
	case client.MethodSessionAttach:
		return s.rpcSessionAttach(cc, sessID, params)
	case client.MethodSessionAttachA:
		return s.rpcSessionAttachAll(cc, params)
	case client.MethodSessionDetach:
		return s.rpcSessionDetach(cc, sessID)
	case client.MethodSessionRename, "session.set_label":
		return s.rpcSessionRename(sessID, stringArg(params, "label"), cc)
	case client.MethodSessionMove:
		return s.rpcSessionMove(sessID, intArg(params, "index"), cc)
	case client.MethodBlockList, "session.list_blocks":
		return s.rpcListBlocks(sessID, cc)
	case "session.list_clients":
		return s.rpcListClients(sessID), nil
	case client.MethodBlockDescribe, "session.describe_block":
		return s.rpcDescribeBlock(sessID, stringArg(params, "block_id"), cc)
	case "session.own_block":
		return s.rpcOwnBlock(cc, sessID, stringArg(params, "block_id"), true)
	case "session.disown_block":
		return s.rpcOwnBlock(cc, sessID, stringArg(params, "block_id"), false)
	case "session.help":
		return s.methodDocs(), nil

	// --- Window ---
	case client.MethodWindowNew, "session.new_window":
		return s.rpcWindowNew(sessID, params, cc)
	case client.MethodWindowClose, "session.close_window":
		return s.rpcWindowClose(sessID, stringArg(params, "window_id"), cc)
	case client.MethodWindowFocus, "session.focus_window":
		return s.rpcWindowFocus(sessID, stringArg(params, "window_id"), cc)
	case client.MethodWindowFocusNext, "session.focus_next_window":
		return s.rpcWindowFocusStep(sessID, +1, cc)
	case client.MethodWindowFocusPrev, "session.focus_previous_window":
		return s.rpcWindowFocusStep(sessID, -1, cc)
	case client.MethodWindowRename, "session.set_window_label":
		return s.rpcWindowRename(sessID, stringArg(params, "window_id"), stringArg(params, "label"), cc)
	case client.MethodWindowMove, "session.move_window":
		return s.rpcWindowMove(sessID, stringArg(params, "window_id"), intArg(params, "index"), cc)
	case client.MethodWindowTransfer, "session.transfer_window":
		return s.rpcWindowTransfer(sessID, stringArg(params, "window_id"), stringArg(params, "target_session_id"), params, cc)

	// --- Split / Block / Layer ---
	case client.MethodSplitNew, "session.new_split":
		return s.rpcSplitNew(sessID, params, cc)
	case client.MethodBlockNew, "session.new_block":
		return s.rpcBlockNew(sessID, params, cc)
	case client.MethodBlockClose:
		return s.rpcBlockClose(sessID, stringArg(params, "block_id"), cc)
	case client.MethodBlockFocus, "session.focus_block":
		return s.rpcBlockFocus(sessID, stringArg(params, "block_id"), cc)
	case client.MethodPaneFocusDirection, "session.focus_direction":
		return s.rpcFocusDirection(sessID, stringArg(params, "direction"), cc)
	case client.MethodPaneFocusNext, "session.focus_next_pane":
		return s.rpcFocusPaneStep(sessID, +1, cc)
	case client.MethodPaneFocusPrev, "session.focus_previous_pane":
		return s.rpcFocusPaneStep(sessID, -1, cc)
	case client.MethodPaneResize, "session.resize_pane":
		return s.rpcResizePane(sessID, params, cc)
	case client.MethodSplitBalance, "session.balance_splits":
		return s.rpcBalanceSplits(sessID, stringArg(params, "window_id"), cc)
	case client.MethodBlockZoom, "session.zoom_block":
		return s.rpcZoomBlock(sessID, stringArg(params, "block_id"), boolPtrArg(params, "zoom", "force"), cc)
	case client.MethodBlockSwap, "session.swap_blocks":
		return s.rpcSwapBlocks(sessID, stringArg(params, "first_block_id", "block_a"), stringArg(params, "second_block_id", "block_b"), cc)
	case client.MethodBlockMove, "session.move_block":
		return s.rpcMoveBlock(sessID, params, cc)
	case client.MethodBlockDetach, "session.detach_block":
		return s.rpcDetachBlock(sessID, stringArg(params, "block_id"), cc)
	case client.MethodBlockFloat, "session.float_block":
		return s.rpcFloatBlock(sessID, params, cc)
	case client.MethodLayerNew, "session.new_layer":
		return s.rpcLayerNew(sessID, params, cc)
	case client.MethodLayerResize, "session.resize_layer":
		return s.rpcLayerResize(sessID, params, cc)
	case client.MethodLayerRaise, "session.raise_layer":
		return s.rpcLayerRaiseLower(sessID, stringArg(params, "layer_id"), stringArg(params, "above_id"), true, cc)
	case client.MethodLayerLower, "session.lower_layer":
		return s.rpcLayerRaiseLower(sessID, stringArg(params, "layer_id"), stringArg(params, "below_id"), false, cc)
	case client.MethodLayerSetState, "session.set_layer_state":
		return s.rpcLayerSetState(sessID, stringArg(params, "layer_id"), boolArg(params, "minimized"), cc)
	case client.MethodLayerClose, "session.close_layer":
		return s.rpcLayerClose(sessID, stringArg(params, "layer_id"), cc)
	case client.MethodBlockRename, "session.set_block_label":
		return s.rpcBlockRename(sessID, stringArg(params, "block_id"), stringArg(params, "label"), cc)
	case client.MethodBlockTypes, "block_creator.list":
		return builtinBlockCreators(), nil
	case "block.event":
		return s.rpcBlockEvent(ctx, cc, sessID, params)
	case "block.method":
		return s.rpcBlockMethod(ctx, cc, sessID, params)

	// --- Direct Terminal RPCs & weft.terminal.* ---
	case client.MethodTerminalWrite, "weft.terminal.write",
		client.MethodTerminalSendKey, "weft.terminal.send_key",
		client.MethodTerminalFormat, "weft.terminal.format",
		client.MethodTerminalClear, "weft.terminal.clear",
		client.MethodTerminalReset, "weft.terminal.reset",
		client.MethodTerminalResize, "weft.terminal.resize",
		client.MethodTerminalSize, "weft.terminal.size",
		client.MethodTerminalModes, "weft.terminal.modes",
		client.MethodTerminalPwd, "weft.terminal.pwd",
		client.MethodTerminalTitle, "weft.terminal.title",
		client.MethodTerminalPorts, "weft.terminal.ports",
		client.MethodTerminalProcess, "weft.terminal.process",
		client.MethodTerminalProgramStatus, "weft.terminal.program_status",
		client.MethodTerminalResumeRecords, "weft.terminal.program_resume_records",
		"weft.terminal.search",
		"weft.terminal.exec",
		"weft.terminal.queue_prompt",
		"weft.terminal.queue_list",
		"weft.terminal.queue_clear",
		"weft.terminal.clipboard_read",
		"weft.terminal.list_dir",
		"weft.terminal.download_begin",
		"weft.terminal.upload_begin":
		return s.invokeBlockMethod(ctx, cc, sessID, stringArg(params, "block_id"), msg.Method, params)

	case "weft.browser.navigate", "weft.browser.url",
		"weft.markdown.read", "weft.markdown.open",
		"weft.file.read", "weft.file.open",
		"weft.diff.read", "weft.diff.refresh":
		return s.invokeBlockMethod(ctx, cc, sessID, stringArg(params, "block_id"), msg.Method, params)

	case "agent.message":
		return s.rpcAgentMessage(sessID, params, cc)
	case "agent.inbox":
		return s.rpcAgentInbox(params)
	case "recipe.list":
		return s.rpcRecipeList()
	case "recipe.save":
		return s.rpcRecipeSave(sessID, params, cc)
	case "recipe.open":
		return s.rpcRecipeOpen(sessID, params, cc)
	case "recipe.delete":
		return s.rpcRecipeDelete(params)

	// --- FS / Tunnel / Onboarding Direct RPCs ---
	case "weft.fs.download_begin":
		return s.beginFSDownload(stringArg(params, "path"), boolArg(params, "recursive"))
	case "weft.fs.upload_begin":
		return s.beginFSUpload(stringArg(params, "path"), boolArg(params, "recursive"))
	case "weft.fs.list_dir":
		return listDirResult(resolveBlockPath(stringArg(params, "path"), ""))
	case "weft.tunnel.dial":
		return s.handleTunnelDial(stringArg(params, "network"), stringArg(params, "address"))
	case "weft.tunnel.listen":
		cid := ""
		if cc != nil {
			cid = cc.id
		}
		return s.handleTunnelListen(cid, stringArg(params, "network"), stringArg(params, "address"))
	case "weft.tunnel.info":
		return s.handleTunnelInfo(), nil
	case "weft.tunnel.close":
		return s.handleTunnelClose(stringArg(params, "listener_id"))
	case "weft.onboarding.state", "weft.onboarding.set_step":
		return s.invokeBlockMethod(ctx, cc, sessID, stringArg(params, "block_id"), msg.Method, params)

	// --- Client, Actions & History ---
	case client.MethodClientList:
		return s.rpcListClients(""), nil
	case client.MethodClientInspect:
		return s.rpcClientInspect(stringArg(params, "client_id"), cc)
	case client.MethodClientSetLabel:
		return s.rpcClientSetLabel(stringArg(params, "client_id"), stringArg(params, "label"), cc)
	case client.MethodClientKeymap:
		return s.keymapResponse(cc), nil
	case client.MethodClientAction:
		return s.handleClientAction(ctx, cc, sessID, stringArg(params, "action"), mapArg(params, "args"))
	case "client.key":
		return s.rpcClientKey(ctx, cc, sessID, params)
	case client.MethodClientPerform:
		return s.rpcClientPerform(ctx, cc, sessID, params)
	case client.MethodClientReply:
		return s.rpcClientReply(params)
	case "actions.list":
		return s.rpcActionsList(), nil
	case client.MethodUndoClose, "client.undo_close":
		return s.rpcUndoClose(sessID, cc)
	case client.MethodFocusHistoryReverse, "focus_history.reverse":
		return s.rpcFocusHistoryReverse(sessID, cc)

	// --- Hosts ---
	case client.MethodHostList, "hosts.list":
		return s.rpcHostsList(), nil
	case client.MethodHostPut, "hosts.put":
		return s.rpcHostsPut(msg.Params)
	case client.MethodHostRemove, "hosts.remove":
		return s.rpcHostsRemove(stringArg(params, "host_id"))

	// --- Data Streams, Help & Targets ---
	case client.MethodDataConnect:
		return s.rpcDataConnect(cc, stringArg(params, "block_id"), stringArg(params, "protocol"))
	case client.MethodAPIList, "help.all":
		return s.methodDocs(), nil
	case client.MethodAPIDescribe:
		return s.rpcAPIDescribe(stringArg(params, "method"))
	case "target.resolve":
		return s.rpcTargetResolve(cc, params)
	case "target.complete":
		return s.rpcTargetComplete(params)

	default:
		return nil, protocol.NewRPCError(protocol.ErrCodeUnsupported, fmt.Sprintf("unknown method %q", msg.Method), nil)
	}
}

// --- RPC Handlers ---

func (s *Server) rpcWhoAmI(cc *clientConn) protocol.WhoAmI {
	hostname, _ := os.Hostname()
	if cc == nil {
		return protocol.WhoAmI{
			Principal: &protocol.Principal{ID: "local", Name: "local", Kind: "user"},
			Info:      protocol.ClientInfo{Metadata: map[string]string{"host_id": hostname}},
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	info := cc.info
	if info.Metadata == nil {
		info.Metadata = map[string]string{}
	}
	if _, ok := info.Metadata["host_id"]; !ok && hostname != "" {
		info.Metadata["host_id"] = hostname
	}
	return protocol.WhoAmI{
		ClientID:  cc.id,
		SessionID: cc.sessionID,
		Principal: cc.principal,
		Info:      info,
	}
}

func (s *Server) rpcConfigReload() (any, error) {
	snap, err := s.cfgMgr.Reload()
	if err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
	}
	s.mu.Lock()
	for _, cc := range s.clients {
		if cc.matcher != nil {
			cc.matcher.Update(snap)
		}
	}
	s.mu.Unlock()
	s.publishEvent(protocol.Event{
		Type: "config.reloaded",
	})
	return map[string]any{
		"reloaded":   true,
		"generation": snap.Generation,
		"hash":       snap.Hash,
	}, nil
}

func (s *Server) rpcBootstrap(cc *clientConn, sessID string, params map[string]any) (*client.BootstrapResult, error) {
	if cc != nil {
		if rawInfo, ok := params["client_info"]; ok && rawInfo != nil {
			if b, err := segjson.Marshal(rawInfo); err == nil {
				var ci protocol.ClientInfo
				if segjson.Unmarshal(b, &ci) == nil {
					s.mu.Lock()
					cc.info = ci
					s.mu.Unlock()
				}
			}
		}
	}

	var activeView *protocol.SessionView
	createIfMissing := boolArg(params, "create_if_missing")

	s.mu.Lock()
	var sess *sessionState
	if sessID != "" {
		sess, _ = s.resolveSessionLocked(sessID, cc)
	} else if len(s.sessionOrder) > 0 {
		sess = s.sessions[s.sessionOrder[0]]
	}
	if sess != nil {
		v := s.sessionViewLocked(sess)
		activeView = &v
		if cc != nil {
			cc.sessionID = sess.id
			cc.attachedSessions[sess.id] = true
		}
	}
	s.mu.Unlock()

	if activeView == nil && createIfMissing {
		v, err := s.createSession(blockSpawnSpec{
			Command: stringSliceArg(params, "command"),
			Dir:     stringArg(params, "dir"),
			Env:     stringMapArg(params, "env"),
		}, stringArg(params, "label"), clientIDOf(cc))
		if err != nil {
			return nil, err
		}
		activeView = v
		if cc != nil {
			s.mu.Lock()
			cc.sessionID = v.SessionID
			cc.attachedSessions[v.SessionID] = true
			s.mu.Unlock()
		}
	}

	s.mu.RLock()
	summaries := s.sessionSummariesLocked()
	s.mu.RUnlock()

	km := s.keymapResponse(cc)
	ver := s.serverVersion()
	cid := ""
	if cc != nil {
		cid = cc.id
	}
	return &client.BootstrapResult{
		ClientID:      cid,
		Session:       activeView,
		Sessions:      summaries,
		Keymap:        &km,
		ServerVersion: &ver,
	}, nil
}

func (s *Server) rpcSessionCreate(params map[string]any, cc *clientConn) (*protocol.SessionView, error) {
	return s.createSession(blockSpawnSpec{
		Creator: stringArg(params, "creator"),
		HostID:  stringArg(params, "host_id"),
		Command: stringSliceArg(params, "command"),
		Dir:     stringArg(params, "dir"),
		Env:     stringMapArg(params, "env"),
		Cols:    intArg(params, "cols"),
		Rows:    intArg(params, "rows"),
	}, stringArg(params, "label"), clientIDOf(cc))
}

func (s *Server) rpcSessionView(sessID string, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		return nil, err
	}
	v := s.sessionViewLocked(sess)
	return &v, nil
}

func (s *Server) rpcSessionAttach(cc *clientConn, sessID string, params map[string]any) (*protocol.SessionView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		return nil, err
	}
	if cc != nil {
		if rawInfo, ok := params["client_info"]; ok && rawInfo != nil {
			if b, err := segjson.Marshal(rawInfo); err == nil {
				var ci protocol.ClientInfo
				if segjson.Unmarshal(b, &ci) == nil {
					cc.info = ci
				}
			}
		}
		cc.sessionID = sess.id
		cc.attachedSessions[sess.id] = true
	}
	v := s.sessionViewLocked(sess)
	return &v, nil
}

func (s *Server) rpcSessionAttachAll(cc *clientConn, params map[string]any) ([]protocol.SessionView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cc != nil {
		if rawInfo, ok := params["client_info"]; ok && rawInfo != nil {
			if b, err := segjson.Marshal(rawInfo); err == nil {
				var ci protocol.ClientInfo
				if segjson.Unmarshal(b, &ci) == nil {
					cc.info = ci
				}
			}
		}
		cc.attachAll = true
		for _, id := range s.sessionOrder {
			cc.attachedSessions[id] = true
		}
	}
	views := make([]protocol.SessionView, 0, len(s.sessionOrder))
	for _, id := range s.sessionOrder {
		if sess, ok := s.sessions[id]; ok {
			views = append(views, s.sessionViewLocked(sess))
		}
	}
	return views, nil
}

func (s *Server) rpcSessionDetach(cc *clientConn, sessID string) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cc != nil {
		if sessID != "" {
			delete(cc.attachedSessions, sessID)
			if cc.sessionID == sessID {
				cc.sessionID = ""
			}
		} else {
			cc.attachAll = false
			cc.attachedSessions = make(map[string]bool)
			cc.sessionID = ""
		}
	}
	return map[string]any{"detached": true}, nil
}

func (s *Server) rpcSessionRename(sessID, label string, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	sess.label = label
	s.touchSessionLocked(sess)
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()

	s.publishEvent(protocol.Event{Type: "session.updated", SessionID: sess.id, OriginClientID: clientIDOf(cc)})
	return &v, nil
}

func (s *Server) rpcSessionMove(sessID string, index int, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	cur := slices.Index(s.sessionOrder, sess.id)
	if cur >= 0 {
		s.sessionOrder = append(s.sessionOrder[:cur], s.sessionOrder[cur+1:]...)
		if index < 0 {
			index = 0
		}
		if index > len(s.sessionOrder) {
			index = len(s.sessionOrder)
		}
		s.sessionOrder = slices.Insert(s.sessionOrder, index, sess.id)
	}
	s.touchSessionLocked(sess)
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()
	s.publishEvent(protocol.Event{Type: "session.updated", SessionID: sess.id, OriginClientID: clientIDOf(cc)})
	return &v, nil
}

func (s *Server) rpcServerPorts(sessID string) []protocol.PortInfo {
	s.mu.RLock()
	var blocks []*TerminalBlock
	for _, b := range s.blocks {
		if sessID != "" && b.sessionID != sessID {
			continue
		}
		if tb, ok := b.runtime.(*TerminalBlock); ok && tb != nil {
			blocks = append(blocks, tb)
		}
	}
	s.mu.RUnlock()

	if len(blocks) == 0 {
		return []protocol.PortInfo{}
	}

	rootToBlock := make(map[int]string, len(blocks))
	var unresolved []*TerminalBlock
	for _, tb := range blocks {
		if pid := tb.ShellPID(); pid > 0 {
			rootToBlock[pid] = tb.id
		} else {
			unresolved = append(unresolved, tb)
		}
	}
	// Resolve any direct-command blocks that did not emit OSC 7502 in a single pass.
	// Workaround until NSGo exposes base/terminal.Terminal.Pid():
	// https://github.com/nsgo-dev/nsgo/issues/3559
	if len(unresolved) > 0 {
		if byBlock := sysinfo.BlockPIDsFromEnv(os.Getpid()); len(byBlock) > 0 {
			for _, tb := range unresolved {
				if pid := byBlock[tb.id]; pid > 0 {
					tb.handleShellPID(pid)
					rootToBlock[pid] = tb.id
				}
			}
		}
	}

	ports := sysinfo.ListeningPortsForTrees(rootToBlock, 0)
	if ports == nil {
		return []protocol.PortInfo{}
	}
	return ports
}

func (s *Server) rpcListBlocks(sessID string, cc *clientConn) ([]protocol.BlockView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		return nil, err
	}
	var out []protocol.BlockView
	collectBlock := func(bid string) bool {
		if b, ok := s.blocks[bid]; ok {
			out = append(out, b.toView())
		}
		return true
	}
	for _, w := range sess.windows {
		if w.layout == nil {
			continue
		}
		if w.layout.Tiled != nil && w.layout.Tiled.Tree != nil {
			w.layout.Tiled.Tree.ForEachBlock(collectBlock)
		}
		for _, l := range w.layout.Floating {
			if l.Tree != nil {
				l.Tree.ForEachBlock(collectBlock)
			}
		}
	}
	if out == nil {
		out = []protocol.BlockView{}
	}
	return out, nil
}

func (s *Server) rpcListClients(sessID string) []protocol.ClientRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]protocol.ClientRecord, 0, len(s.clients))
	for _, cc := range s.clients {
		if sessID != "" && cc.sessionID != sessID && !cc.attachedSessions[sessID] {
			continue
		}
		out = append(out, cc.toRecord())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ConnectedAt.Before(out[j].ConnectedAt) })
	return out
}

func (s *Server) rpcDescribeBlock(sessID, blockID string, cc *clientConn) (*protocol.BlockView, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, _, b, err := s.resolveBlockLocked(sessID, blockID, cc)
	if err != nil {
		return nil, err
	}
	v := b.toView()
	return &v, nil
}

func (s *Server) rpcOwnBlock(cc *clientConn, sessID, blockID string, own bool) (*protocol.BlockView, error) {
	s.mu.RLock()
	_, _, b, err := s.resolveBlockLocked(sessID, blockID, cc)
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	if tb, ok := b.runtime.(*TerminalBlock); ok {
		if own && cc != nil {
			tb.SetOwner(cc.id)
		} else if !own {
			if cc == nil || tb.Owner() == cc.id {
				tb.SetOwner("")
			}
		}
	}
	v := b.toView()
	return &v, nil
}

// --- Window Handlers ---

func (s *Server) rpcWindowNew(sessID string, params map[string]any, cc *clientConn) (*protocol.WindowView, error) {
	s.mu.RLock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	var sid string
	if sess != nil {
		sid = sess.id
	}
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}

	winID := protocol.NewWindowID()
	blk, err := s.spawnBlock(blockSpawnSpec{
		SessionID: sid,
		WindowID:  winID,
		Label:     stringArg(params, "label"),
		Creator:   stringArg(params, "creator"),
		Flavor:    stringArg(params, "flavor"),
		HostID:    stringArg(params, "host_id"),
		Command:   stringSliceArg(params, "command"),
		Dir:       stringArg(params, "dir"),
		Env:       stringMapArg(params, "env"),
		Args:      mapArg(params, "args"),
		Cols:      intArg(params, "cols"),
		Rows:      intArg(params, "rows"),
	})
	if err != nil {
		return nil, err
	}

	focus := true
	if fp := boolPtrArg(params, "focus"); fp != nil {
		focus = *fp
	}

	s.mu.Lock()
	sess, ok := s.sessions[sid]
	if !ok {
		s.mu.Unlock()
		_ = blk.runtime.Close()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "session no longer exists", nil)
	}
	if prevW, _ := s.findWindowLocked(sess, sess.activeWindowID); prevW != nil && focus {
		s.pushFocusLocked(sess, prevW.id, prevW.layout.FocusedBlockID)
	}
	win := &windowState{
		id:        winID,
		label:     stringArg(params, "label"),
		layout:    layout.NewWindowLayout(protocol.NewLayerID(), blk.id),
		createdAt: time.Now().UTC(),
	}
	sess.windows = append(sess.windows, win)
	if focus || sess.activeWindowID == "" {
		sess.activeWindowID = winID
	}
	s.blocks[blk.id] = blk
	s.touchSessionLocked(sess)
	wv := s.windowViewLocked(win)
	s.mu.Unlock()

	s.publishEvent(protocol.Event{
		Type:           "window.created",
		SessionID:      sid,
		WindowID:       winID,
		BlockID:        blk.id,
		OriginClientID: clientIDOf(cc),
	})
	return &wv, nil
}

func (s *Server) rpcWindowClose(sessID, winID string, cc *clientConn) (any, error) {
	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	w, idx := s.findWindowLocked(sess, winID)
	if w == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("window %q not found", winID), nil)
	}
	closedID := w.id
	var toClose []*blockEntry
	collectClose := func(bid string) bool {
		if b, ok := s.blocks[bid]; ok {
			toClose = append(toClose, b)
			delete(s.blocks, bid)
		}
		return true
	}
	if w.layout != nil {
		if w.layout.Tiled != nil && w.layout.Tiled.Tree != nil {
			w.layout.Tiled.Tree.ForEachBlock(collectClose)
		}
		for _, l := range w.layout.Floating {
			if l.Tree != nil {
				l.Tree.ForEachBlock(collectClose)
			}
		}
	}
	if len(toClose) > 0 {
		first := toClose[0]
		s.pushUndoLocked(sess, closedEntry{
			wasWindow:   true,
			windowLabel: w.label,
			blockLabel:  first.label,
			creator:     first.creatorName,
			flavor:      first.flavor,
			hostID:      first.hostID,
			command:     first.command,
			dir:         first.dir,
			env:         first.env,
		})
	}
	sess.windows = append(sess.windows[:idx], sess.windows[idx+1:]...)
	if sess.activeWindowID == closedID {
		if len(sess.windows) > 0 {
			nextIdx := idx
			if nextIdx >= len(sess.windows) {
				nextIdx = len(sess.windows) - 1
			}
			sess.activeWindowID = sess.windows[nextIdx].id
		} else {
			sess.activeWindowID = ""
		}
	}
	s.touchSessionLocked(sess)
	sid := sess.id
	s.mu.Unlock()

	for _, b := range toClose {
		if b.runtime != nil {
			_ = b.runtime.Close()
		}
	}

	s.publishEvent(protocol.Event{
		Type:           "window.closed",
		SessionID:      sid,
		WindowID:       closedID,
		OriginClientID: clientIDOf(cc),
	})
	return map[string]any{"closed": closedID}, nil
}

func (s *Server) rpcWindowFocus(sessID, winID string, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	w, _ := s.findWindowLocked(sess, winID)
	if w == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("window %q not found", winID), nil)
	}
	if prevW, _ := s.findWindowLocked(sess, sess.activeWindowID); prevW != nil && prevW.id != w.id {
		s.pushFocusLocked(sess, prevW.id, prevW.layout.FocusedBlockID)
	}
	sess.activeWindowID = w.id
	s.touchSessionLocked(sess)
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()

	s.publishEvent(protocol.Event{Type: "window.focused", SessionID: sess.id, WindowID: w.id, OriginClientID: clientIDOf(cc)})
	return &v, nil
}

func (s *Server) rpcWindowFocusStep(sessID string, delta int, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if len(sess.windows) == 0 {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "session has no windows", nil)
	}
	_, idx := s.findWindowLocked(sess, sess.activeWindowID)
	if idx < 0 {
		idx = 0
	}
	prevW := sess.windows[idx]
	nextIdx := (idx + delta + len(sess.windows)) % len(sess.windows)
	nextW := sess.windows[nextIdx]
	if prevW.id != nextW.id {
		s.pushFocusLocked(sess, prevW.id, prevW.layout.FocusedBlockID)
	}
	sess.activeWindowID = nextW.id
	s.touchSessionLocked(sess)
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()
	s.publishEvent(protocol.Event{Type: "window.focused", SessionID: sess.id, WindowID: nextW.id, OriginClientID: clientIDOf(cc)})
	return &v, nil
}

func (s *Server) rpcWindowRename(sessID, winID, label string, cc *clientConn) (*protocol.WindowView, error) {
	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	w, _ := s.findWindowLocked(sess, winID)
	if w == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("window %q not found", winID), nil)
	}
	w.label = label
	s.touchSessionLocked(sess)
	wv := s.windowViewLocked(w)
	s.mu.Unlock()
	s.publishEvent(protocol.Event{Type: "window.updated", SessionID: sess.id, WindowID: w.id, OriginClientID: clientIDOf(cc)})
	return &wv, nil
}

func (s *Server) rpcWindowMove(sessID, winID string, index int, cc *clientConn) (*protocol.SessionView, error) {
	return s.moveWindow(sessID, winID, index, false, cc)
}

func (s *Server) moveWindow(sessID, winID string, index int, relative bool, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	w, idx := s.findWindowLocked(sess, winID)
	if w == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("window %q not found", winID), nil)
	}
	if relative {
		index += idx
	}
	sess.windows = append(sess.windows[:idx], sess.windows[idx+1:]...)
	if index < 0 {
		index = 0
	}
	if index > len(sess.windows) {
		index = len(sess.windows)
	}
	sess.windows = slices.Insert(sess.windows, index, w)
	s.touchSessionLocked(sess)
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()
	s.publishEvent(protocol.Event{Type: "window.updated", SessionID: sess.id, WindowID: w.id, OriginClientID: clientIDOf(cc)})
	return &v, nil
}

func (s *Server) rpcWindowTransfer(sessID, winID, targetSessID string, params map[string]any, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	src, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	dst, err := s.resolveSessionLocked(targetSessID, nil)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	w, idx := s.findWindowLocked(src, winID)
	if w == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("window %q not found", winID), nil)
	}
	if src.id == dst.id {
		v := s.sessionViewLocked(dst)
		s.mu.Unlock()
		return &v, nil
	}
	src.windows = append(src.windows[:idx], src.windows[idx+1:]...)
	if src.activeWindowID == w.id {
		if len(src.windows) > 0 {
			src.activeWindowID = src.windows[0].id
		} else {
			src.activeWindowID = ""
		}
	}
	index := len(dst.windows)
	if _, ok := params["index"]; ok {
		index = min(index, max(0, intArg(params, "index")))
	}
	dst.windows = slices.Insert(dst.windows, index, w)
	if focus := boolPtrArg(params, "focus"); focus == nil || *focus || dst.activeWindowID == "" {
		dst.activeWindowID = w.id
	}
	updateSession := func(bid string) bool {
		if b, ok := s.blocks[bid]; ok {
			b.sessionID = dst.id
			if tb, ok := b.runtime.(*TerminalBlock); ok {
				tb.sessionID = dst.id
			}
		}
		return true
	}
	if w.layout != nil {
		if w.layout.Tiled != nil && w.layout.Tiled.Tree != nil {
			w.layout.Tiled.Tree.ForEachBlock(updateSession)
		}
		for _, l := range w.layout.Floating {
			if l.Tree != nil {
				l.Tree.ForEachBlock(updateSession)
			}
		}
	}
	s.touchSessionLocked(src)
	s.touchSessionLocked(dst)
	v := s.sessionViewLocked(dst)
	s.mu.Unlock()
	s.publishEvent(protocol.Event{Type: "window.updated", SessionID: src.id, WindowID: w.id, OriginClientID: clientIDOf(cc)})
	s.publishEvent(protocol.Event{Type: "window.updated", SessionID: dst.id, WindowID: w.id, OriginClientID: clientIDOf(cc)})
	return &v, nil
}

// --- Split / Block / Layer Handlers ---

func resolveSplitDirection(axis, direction string, before bool) layout.Direction {
	switch strings.ToLower(strings.TrimSpace(direction)) {
	case "left":
		return layout.DirLeft
	case "right":
		return layout.DirRight
	case "up", "above":
		return layout.DirUp
	case "down", "below":
		return layout.DirDown
	case "auto":
		return layout.DirAuto
	}
	switch strings.ToLower(strings.TrimSpace(axis)) {
	case protocol.AxisVertical:
		if before {
			return layout.DirUp
		}
		return layout.DirDown
	case protocol.AxisHorizontal:
		if before {
			return layout.DirLeft
		}
		return layout.DirRight
	default:
		if before {
			return layout.DirLeft
		}
		return layout.DirRight
	}
}

func (s *Server) rpcSplitNew(sessID string, params map[string]any, cc *clientConn) (*protocol.BlockView, error) {
	s.mu.RLock()
	sess, w, targetBlk, err := s.resolveBlockLocked(sessID, stringArg(params, "target_block_id", "block_id"), cc)
	var sid, wid, targetID string
	if err == nil {
		sid = sess.id
		wid = w.id
		targetID = targetBlk.id
	}
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}

	dir := resolveSplitDirection(stringArg(params, "axis"), stringArg(params, "direction"), boolArg(params, "before"))
	newBlk, err := s.spawnBlock(blockSpawnSpec{
		SessionID: sid,
		WindowID:  wid,
		Label:     stringArg(params, "label"),
		Creator:   stringArg(params, "creator"),
		Flavor:    stringArg(params, "flavor"),
		HostID:    stringArg(params, "host_id"),
		Command:   stringSliceArg(params, "command"),
		Dir:       stringArg(params, "dir"),
		Env:       stringMapArg(params, "env"),
		Args:      mapArg(params, "args"),
		Cols:      intArg(params, "cols"),
		Rows:      intArg(params, "rows"),
	})
	if err != nil {
		return nil, err
	}

	focus := true
	if fp := boolPtrArg(params, "focus"); fp != nil {
		focus = *fp
	}

	s.mu.Lock()
	sess, ok := s.sessions[sid]
	if !ok {
		s.mu.Unlock()
		_ = newBlk.runtime.Close()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "session not found", nil)
	}
	w, _ = s.findWindowLocked(sess, wid)
	if w == nil {
		s.mu.Unlock()
		_ = newBlk.runtime.Close()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "window not found", nil)
	}
	layer := w.layout.FindLayer(targetID)
	if layer == nil {
		layer = w.layout.Tiled
	}
	if err := layer.Tree.Split(targetID, dir, newBlk.id); err != nil {
		s.mu.Unlock()
		_ = newBlk.runtime.Close()
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
	}
	if ratio, hasRatio := floatArg(params, "ratio"); hasRatio && ratio > 0 {
		// Adjust the newly created split node ratio if requested.
		setRatioAroundBlock(layer.Tree.Root, newBlk.id, ratio)
	}
	if focus {
		s.pushFocusLocked(sess, w.id, w.layout.FocusedBlockID)
		w.layout.FocusedBlockID = newBlk.id
	}
	s.blocks[newBlk.id] = newBlk
	s.touchSessionLocked(sess)
	bv := newBlk.toView()
	s.mu.Unlock()

	s.publishEvent(protocol.Event{
		Type:           "block.created",
		SessionID:      sid,
		WindowID:       wid,
		BlockID:        newBlk.id,
		OriginClientID: clientIDOf(cc),
	})
	return &bv, nil
}

func setRatioAroundBlock(n *layout.Node, blockID string, ratio float64) bool {
	if n == nil || n.IsLeaf() {
		return false
	}
	if (n.First != nil && n.First.IsLeaf() && n.First.BlockID == blockID) ||
		(n.Second != nil && n.Second.IsLeaf() && n.Second.BlockID == blockID) {
		if ratio < layout.MinRatio {
			ratio = layout.MinRatio
		}
		if ratio > layout.MaxRatio {
			ratio = layout.MaxRatio
		}
		n.Ratio = ratio
		return true
	}
	return setRatioAroundBlock(n.First, blockID, ratio) || setRatioAroundBlock(n.Second, blockID, ratio)
}

func (s *Server) rpcBlockNew(sessID string, params map[string]any, cc *clientConn) (*protocol.BlockView, error) {
	s.mu.RLock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.RUnlock()
		return nil, err
	}
	w, _ := s.findWindowLocked(sess, stringArg(params, "window_id"))
	if w == nil {
		s.mu.RUnlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "window not found", nil)
	}
	sid := sess.id
	wid := w.id
	targetID := stringArg(params, "target_block_id")
	if targetID == "" {
		targetID = w.layout.FocusedBlockID
	}
	s.mu.RUnlock()

	blk, err := s.spawnBlock(blockSpawnSpec{
		SessionID: sid,
		WindowID:  wid,
		Label:     stringArg(params, "label"),
		Creator:   stringArg(params, "creator"),
		Flavor:    stringArg(params, "flavor"),
		HostID:    stringArg(params, "host_id"),
		Command:   stringSliceArg(params, "command"),
		Dir:       stringArg(params, "dir"),
		Env:       stringMapArg(params, "env"),
		Cols:      intArg(params, "cols"),
		Rows:      intArg(params, "rows"),
		Args:      mapArg(params, "args"),
	})
	if err != nil {
		return nil, err
	}

	focus := true
	if fp := boolPtrArg(params, "focus"); fp != nil {
		focus = *fp
	}
	dir := resolveSplitDirection(stringArg(params, "axis"), stringArg(params, "direction"), false)

	s.mu.Lock()
	sess, ok := s.sessions[sid]
	if !ok {
		s.mu.Unlock()
		_ = blk.runtime.Close()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "session not found", nil)
	}
	w, _ = s.findWindowLocked(sess, wid)
	if w == nil {
		s.mu.Unlock()
		_ = blk.runtime.Close()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "window not found", nil)
	}

	layer := w.layout.Tiled
	if lid := stringArg(params, "layer_id"); lid != "" {
		for _, l := range w.layout.AllLayers() {
			if l.LayerID == lid {
				layer = l
				break
			}
		}
	} else if targetID != "" {
		if fl := w.layout.FindLayer(targetID); fl != nil {
			layer = fl
		}
	}

	if layer.Tree == nil || layer.Tree.Root == nil {
		layer.Tree = layout.NewTree(blk.id)
	} else {
		splitTarget := targetID
		if !layer.Tree.Contains(splitTarget) {
			if lastID := layer.Tree.LastBlockID(); lastID != "" {
				splitTarget = lastID
			}
		}
		if err := layer.Tree.Split(splitTarget, dir, blk.id); err != nil {
			s.mu.Unlock()
			_ = blk.runtime.Close()
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
		}
	}
	if focus {
		s.pushFocusLocked(sess, w.id, w.layout.FocusedBlockID)
		w.layout.FocusedBlockID = blk.id
	}
	s.blocks[blk.id] = blk
	s.touchSessionLocked(sess)
	bv := blk.toView()
	s.mu.Unlock()

	s.publishEvent(protocol.Event{
		Type:           "block.created",
		SessionID:      sid,
		WindowID:       wid,
		BlockID:        blk.id,
		OriginClientID: clientIDOf(cc),
	})
	return &bv, nil
}

func (s *Server) rpcBlockClose(sessID, blockID string, cc *clientConn) (any, error) {
	s.mu.Lock()
	sess, w, blk, err := s.resolveBlockLocked(sessID, blockID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}

	layer := w.layout.FindLayer(blk.id)
	if layer != nil && layer.Tree != nil {
		nextFocus, empty, _ := layer.Tree.Remove(blk.id)
		if w.layout.ZoomedBlockID == blk.id {
			w.layout.ZoomedBlockID = ""
		}
		if empty && layer.Kind == protocol.LayerKindFloating {
			_, _ = w.layout.CloseLayer(layer.LayerID)
		}
		if w.layout.FocusedBlockID == blk.id {
			if nextFocus != "" {
				w.layout.FocusedBlockID = nextFocus
			} else {
				w.layout.FocusedBlockID = firstBlockInWindow(w)
			}
		}
	}
	delete(s.blocks, blk.id)

	// Never leave an empty 0-block zombie window behind after closing its last block.
	windowPruned := firstBlockInWindow(w) == ""
	undoEntry := closedEntry{
		wasWindow:  windowPruned,
		windowID:   w.id,
		blockLabel: blk.label,
		creator:    blk.creatorName,
		flavor:     blk.flavor,
		hostID:     blk.hostID,
		command:    blk.command,
		dir:        blk.dir,
		env:        blk.env,
	}
	if windowPruned {
		undoEntry.windowLabel = w.label
		for idx, cand := range sess.windows {
			if cand.id == w.id {
				sess.windows = append(sess.windows[:idx], sess.windows[idx+1:]...)
				if sess.activeWindowID == w.id {
					if len(sess.windows) > 0 {
						nextIdx := idx
						if nextIdx >= len(sess.windows) {
							nextIdx = len(sess.windows) - 1
						}
						sess.activeWindowID = sess.windows[nextIdx].id
					} else {
						sess.activeWindowID = ""
					}
				}
				break
			}
		}
	}
	s.pushUndoLocked(sess, undoEntry)

	s.touchSessionLocked(sess)
	sid := sess.id
	wid := w.id
	bid := blk.id
	s.mu.Unlock()

	if blk.runtime != nil {
		_ = blk.runtime.Close()
	}

	s.publishEvent(protocol.Event{
		Type:           "block.closed",
		SessionID:      sid,
		WindowID:       wid,
		BlockID:        bid,
		OriginClientID: clientIDOf(cc),
	})
	if windowPruned {
		s.publishEvent(protocol.Event{
			Type:           "window.closed",
			SessionID:      sid,
			WindowID:       wid,
			OriginClientID: clientIDOf(cc),
		})
	}
	return map[string]any{"closed": bid, "window_closed": windowPruned}, nil
}

func firstBlockInWindow(w *windowState) string {
	if w.layout == nil {
		return ""
	}
	if w.layout.Tiled != nil && w.layout.Tiled.Tree != nil {
		if id := w.layout.Tiled.Tree.FirstBlockID(); id != "" {
			return id
		}
	}
	for _, l := range w.layout.Floating {
		if l.Tree != nil {
			if id := l.Tree.FirstBlockID(); id != "" {
				return id
			}
		}
	}
	return ""
}

func (s *Server) rpcBlockFocus(sessID, blockID string, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, w, blk, err := s.resolveBlockLocked(sessID, blockID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if prevW, _ := s.findWindowLocked(sess, sess.activeWindowID); prevW != nil {
		s.pushFocusLocked(sess, prevW.id, prevW.layout.FocusedBlockID)
	}
	sess.activeWindowID = w.id
	w.layout.FocusedBlockID = blk.id
	s.touchSessionLocked(sess)
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()

	s.publishEvent(protocol.Event{
		Type:           "block.focused",
		SessionID:      sess.id,
		WindowID:       w.id,
		BlockID:        blk.id,
		OriginClientID: clientIDOf(cc),
	})
	return &v, nil
}

func (s *Server) rpcFocusDirection(sessID, dirStr string, cc *clientConn) (*protocol.SessionView, error) {
	var dir layout.Direction
	switch strings.ToLower(strings.TrimSpace(dirStr)) {
	case "left":
		dir = layout.DirLeft
	case "right":
		dir = layout.DirRight
	case "up":
		dir = layout.DirUp
	case "down":
		dir = layout.DirDown
	default:
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("invalid direction %q", dirStr), nil)
	}

	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	w, _ := s.findWindowLocked(sess, sess.activeWindowID)
	if w == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "no active window", nil)
	}
	curID := w.layout.FocusedBlockID
	layer := w.layout.FindLayer(curID)
	if layer == nil {
		layer = w.layout.Tiled
	}
	if layer != nil && layer.Tree != nil {
		if nextID, ok := layer.Tree.FocusDirection(curID, dir); ok && nextID != curID {
			s.pushFocusLocked(sess, w.id, curID)
			w.layout.FocusedBlockID = nextID
			s.touchSessionLocked(sess)
		}
	}
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()
	return &v, nil
}

func (s *Server) rpcFocusPaneStep(sessID string, delta int, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	w, _ := s.findWindowLocked(sess, sess.activeWindowID)
	if w == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "no active window", nil)
	}
	var order []string
	for _, l := range w.layout.AllLayers() {
		if l.Minimized || l.Tree == nil {
			continue
		}
		order = append(order, l.Tree.BlockOrder()...)
	}
	if len(order) > 0 {
		idx := slices.Index(order, w.layout.FocusedBlockID)
		if idx < 0 {
			idx = 0
		}
		nextID := order[(idx+delta+len(order))%len(order)]
		if nextID != w.layout.FocusedBlockID {
			s.pushFocusLocked(sess, w.id, w.layout.FocusedBlockID)
			w.layout.FocusedBlockID = nextID
			s.touchSessionLocked(sess)
		}
	}
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()
	return &v, nil
}

func (s *Server) rpcResizePane(sessID string, params map[string]any, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, w, blk, err := s.resolveBlockLocked(sessID, stringArg(params, "block_id"), cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	layer := w.layout.FindLayer(blk.id)
	if layer == nil || layer.Tree == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "block layout not found", nil)
	}

	if ratio, ok := floatArg(params, "ratio"); ok {
		if rawPath, hasPath := params["path"]; hasPath {
			pathStr, _ := rawPath.(string)
			if err := layer.Tree.SetSplitRatio(pathStr, ratio); err != nil {
				s.mu.Unlock()
				return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
			}
		} else if !setRatioAroundBlock(layer.Tree.Root, blk.id, ratio) {
			s.mu.Unlock()
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "block has no parent split to resize", nil)
		}
	} else {
		dirStr := strings.ToLower(strings.TrimSpace(stringArg(params, "direction")))
		var dir layout.Direction
		switch dirStr {
		case "left":
			dir = layout.DirLeft
		case "right":
			dir = layout.DirRight
		case "up":
			dir = layout.DirUp
		case "down":
			dir = layout.DirDown
		default:
			s.mu.Unlock()
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("invalid resize direction %q", dirStr), nil)
		}
		delta, ok := floatArg(params, "delta")
		if !ok || delta == 0 {
			delta = 0.05
		}
		if err := layer.Tree.Resize(blk.id, dir, delta); err != nil {
			s.mu.Unlock()
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
		}
	}

	s.touchSessionLocked(sess)
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()
	return &v, nil
}

func (s *Server) rpcBalanceSplits(sessID, winID string, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	w, _ := s.findWindowLocked(sess, winID)
	if w == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "window not found", nil)
	}
	for _, l := range w.layout.AllLayers() {
		if l.Tree != nil {
			l.Tree.Balance()
		}
	}
	s.touchSessionLocked(sess)
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()
	return &v, nil
}

func (s *Server) rpcZoomBlock(sessID, blockID string, force *bool, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, w, blk, err := s.resolveBlockLocked(sessID, blockID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if _, err := w.layout.ToggleZoom(blk.id, force); err != nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
	}
	s.touchSessionLocked(sess)
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()
	return &v, nil
}

func (s *Server) rpcSwapBlocks(sessID, firstID, secondID string, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, wA, blkA, err := s.resolveBlockLocked(sessID, firstID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	_, wB, blkB, err := s.resolveBlockLocked(sess.id, secondID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if wA.id == wB.id {
		lA := wA.layout.FindLayer(blkA.id)
		lB := wB.layout.FindLayer(blkB.id)
		if lA != nil && lA == lB {
			if err := lA.Tree.Swap(blkA.id, blkB.id); err != nil {
				s.mu.Unlock()
				return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
			}
		}
	}
	s.touchSessionLocked(sess)
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()
	return &v, nil
}

func (s *Server) rpcMoveBlock(sessID string, params map[string]any, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, srcWin, srcBlk, err := s.resolveBlockLocked(sessID, stringArg(params, "block_id"), cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}

	targetBlockID := stringArg(params, "target_block_id")
	targetWinID := stringArg(params, "target_window_id")
	dir := resolveSplitDirection(stringArg(params, "axis"), stringArg(params, "direction"), boolArg(params, "before"))

	srcLayer := srcWin.layout.FindLayer(srcBlk.id)
	if srcLayer == nil || srcLayer.Tree == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "source block layer not found", nil)
	}

	if targetBlockID != "" {
		_, dstWin, dstBlk, err := s.resolveBlockLocked(sess.id, targetBlockID, cc)
		if err != nil {
			s.mu.Unlock()
			return nil, err
		}
		dstLayer := dstWin.layout.FindLayer(dstBlk.id)
		if srcWin.id == dstWin.id && srcLayer == dstLayer {
			if err := srcLayer.Tree.Move(srcBlk.id, dstBlk.id, dir); err != nil {
				s.mu.Unlock()
				return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
			}
		} else {
			_, _, _ = srcLayer.Tree.Remove(srcBlk.id)
			if err := dstLayer.Tree.Split(dstBlk.id, dir, srcBlk.id); err != nil {
				s.mu.Unlock()
				return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
			}
			srcBlk.windowID = dstWin.id
			if tb, ok := srcBlk.runtime.(*TerminalBlock); ok {
				tb.windowID = dstWin.id
			}
			dstWin.layout.FocusedBlockID = srcBlk.id
		}
	} else if targetWinID != "" {
		dstWin, _ := s.findWindowLocked(sess, targetWinID)
		if dstWin == nil {
			s.mu.Unlock()
			return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("window %q not found", targetWinID), nil)
		}
		_, _, _ = srcLayer.Tree.Remove(srcBlk.id)
		if dstWin.layout.Tiled.Tree.Root == nil {
			dstWin.layout.Tiled.Tree = layout.NewTree(srcBlk.id)
		} else {
			_ = dstWin.layout.Tiled.Tree.Split(dstWin.layout.Tiled.Tree.LastBlockID(), dir, srcBlk.id)
		}
		srcBlk.windowID = dstWin.id
		if tb, ok := srcBlk.runtime.(*TerminalBlock); ok {
			tb.windowID = dstWin.id
		}
		dstWin.layout.FocusedBlockID = srcBlk.id
	}

	s.touchSessionLocked(sess)
	v := s.sessionViewLocked(sess)
	s.mu.Unlock()
	return &v, nil
}

func (s *Server) rpcDetachBlock(sessID, blockID string, cc *clientConn) (*protocol.WindowView, error) {
	s.mu.Lock()
	sess, srcWin, blk, err := s.resolveBlockLocked(sessID, blockID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	srcLayer := srcWin.layout.FindLayer(blk.id)
	if srcLayer != nil && srcLayer.Tree != nil {
		nextFocus, _, _ := srcLayer.Tree.Remove(blk.id)
		if srcWin.layout.FocusedBlockID == blk.id {
			srcWin.layout.FocusedBlockID = nextFocus
		}
	}
	newWinID := protocol.NewWindowID()
	blk.windowID = newWinID
	if tb, ok := blk.runtime.(*TerminalBlock); ok {
		tb.windowID = newWinID
	}
	newWin := &windowState{
		id:        newWinID,
		label:     blk.label,
		layout:    layout.NewWindowLayout(protocol.NewLayerID(), blk.id),
		createdAt: time.Now().UTC(),
	}
	sess.windows = append(sess.windows, newWin)
	sess.activeWindowID = newWinID
	s.touchSessionLocked(sess)
	wv := s.windowViewLocked(newWin)
	s.mu.Unlock()
	return &wv, nil
}

func (s *Server) rpcFloatBlock(sessID string, params map[string]any, cc *clientConn) (*protocol.LayerView, error) {
	s.mu.Lock()
	sess, w, blk, err := s.resolveBlockLocked(sessID, stringArg(params, "block_id"), cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	bounds, _ := boundsArg(params, "bounds")
	layer, err := w.layout.FloatBlock(blk.id, bounds)
	if err != nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
	}
	s.touchSessionLocked(sess)
	views := w.layout.ToLayerViews(func(bid string) (protocol.BlockView, bool) {
		b, ok := s.blocks[bid]
		if !ok {
			return protocol.BlockView{}, false
		}
		return b.toView(), true
	})
	s.mu.Unlock()

	for i := range views {
		if views[i].LayerID == layer.LayerID {
			return &views[i], nil
		}
	}
	return nil, protocol.NewRPCError(protocol.ErrCodeInternal, "floating layer missing after creation", nil)
}

func (s *Server) rpcLayerNew(sessID string, params map[string]any, cc *clientConn) (*protocol.LayerView, error) {
	s.mu.RLock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.RUnlock()
		return nil, err
	}
	w, _ := s.findWindowLocked(sess, stringArg(params, "window_id"))
	if w == nil {
		s.mu.RUnlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "window not found", nil)
	}
	sid := sess.id
	wid := w.id
	s.mu.RUnlock()

	blk, err := s.spawnBlock(blockSpawnSpec{
		SessionID: sid,
		WindowID:  wid,
		Label:     stringArg(params, "label"),
		Creator:   stringArg(params, "creator"),
		Command:   stringSliceArg(params, "command"),
		Dir:       stringArg(params, "dir"),
		Env:       stringMapArg(params, "env"),
	})
	if err != nil {
		return nil, err
	}
	bounds, _ := boundsArg(params, "bounds")

	s.mu.Lock()
	sess, ok := s.sessions[sid]
	if !ok {
		s.mu.Unlock()
		_ = blk.runtime.Close()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "session not found", nil)
	}
	w, _ = s.findWindowLocked(sess, wid)
	if w == nil {
		s.mu.Unlock()
		_ = blk.runtime.Close()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "window not found", nil)
	}
	layer := w.layout.NewFloatingLayer(protocol.NewLayerID(), blk.id, bounds)
	s.blocks[blk.id] = blk
	s.touchSessionLocked(sess)
	views := w.layout.ToLayerViews(func(bid string) (protocol.BlockView, bool) {
		b, ok := s.blocks[bid]
		if !ok {
			return protocol.BlockView{}, false
		}
		return b.toView(), true
	})
	s.mu.Unlock()

	for i := range views {
		if views[i].LayerID == layer.LayerID {
			return &views[i], nil
		}
	}
	return nil, protocol.NewRPCError(protocol.ErrCodeInternal, "layer missing after creation", nil)
}

func (s *Server) findWindowByLayerLocked(sess *sessionState, layerID string) *windowState {
	for _, w := range sess.windows {
		for _, l := range w.layout.AllLayers() {
			if l.LayerID == layerID {
				return w
			}
		}
	}
	return nil
}

func (s *Server) layerViewLocked(w *windowState, layerID string) *protocol.LayerView {
	views := w.layout.ToLayerViews(func(bid string) (protocol.BlockView, bool) {
		b, ok := s.blocks[bid]
		if !ok {
			return protocol.BlockView{}, false
		}
		return b.toView(), true
	})
	for i := range views {
		if views[i].LayerID == layerID {
			return &views[i]
		}
	}
	return nil
}

func (s *Server) rpcLayerResize(sessID string, params map[string]any, cc *clientConn) (*protocol.LayerView, error) {
	layerID := stringArg(params, "layer_id")
	bounds, ok := boundsArg(params, "bounds")
	if !ok {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "bounds [x,y,w,h] required", nil)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		return nil, err
	}
	w := s.findWindowByLayerLocked(sess, layerID)
	if w == nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("layer %q not found", layerID), nil)
	}
	if err := w.layout.ResizeLayer(layerID, bounds); err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
	}
	s.touchSessionLocked(sess)
	return s.layerViewLocked(w, layerID), nil
}

func (s *Server) rpcLayerRaiseLower(sessID, layerID, relID string, raise bool, cc *clientConn) (*protocol.LayerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		return nil, err
	}
	w := s.findWindowByLayerLocked(sess, layerID)
	if w == nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("layer %q not found", layerID), nil)
	}
	if raise {
		err = w.layout.RaiseLayer(layerID, relID)
	} else {
		err = w.layout.LowerLayer(layerID, relID)
	}
	if err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
	}
	s.touchSessionLocked(sess)
	return s.layerViewLocked(w, layerID), nil
}

func (s *Server) rpcLayerSetState(sessID, layerID string, minimized bool, cc *clientConn) (*protocol.LayerView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		return nil, err
	}
	w := s.findWindowByLayerLocked(sess, layerID)
	if w == nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("layer %q not found", layerID), nil)
	}
	if err := w.layout.SetLayerMinimized(layerID, minimized); err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
	}
	s.touchSessionLocked(sess)
	return s.layerViewLocked(w, layerID), nil
}

func (s *Server) rpcLayerClose(sessID, layerID string, cc *clientConn) (any, error) {
	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	w := s.findWindowByLayerLocked(sess, layerID)
	if w == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("layer %q not found", layerID), nil)
	}
	removed, err := w.layout.CloseLayer(layerID)
	if err != nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
	}
	var toClose []*blockEntry
	for _, bid := range removed {
		if b, ok := s.blocks[bid]; ok {
			toClose = append(toClose, b)
			delete(s.blocks, bid)
		}
	}
	s.touchSessionLocked(sess)
	s.mu.Unlock()

	for _, b := range toClose {
		if b.runtime != nil {
			_ = b.runtime.Close()
		}
	}
	return map[string]any{"closed": layerID, "blocks": removed}, nil
}

func (s *Server) rpcBlockRename(sessID, blockID, label string, cc *clientConn) (*protocol.BlockView, error) {
	s.mu.Lock()
	sess, _, blk, err := s.resolveBlockLocked(sessID, blockID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	blk.label = label
	s.touchSessionLocked(sess)
	bv := blk.toView()
	s.mu.Unlock()
	return &bv, nil
}

func (s *Server) rpcBlockEvent(ctx context.Context, cc *clientConn, sessID string, params map[string]any) (any, error) {
	blockID := stringArg(params, "block_id")
	eventType := stringArg(params, "event", "type")
	data := mapArg(params, "data")
	if data == nil {
		data = params
	}
	s.mu.RLock()
	_, _, blk, err := s.resolveBlockLocked(sessID, blockID, cc)
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	cid := ""
	if cc != nil {
		cid = cc.id
	}
	return blk.runtime.HandleEvent(ctx, s, cid, eventType, data)
}

func (s *Server) rpcBlockMethod(ctx context.Context, cc *clientConn, sessID string, params map[string]any) (any, error) {
	blockID := stringArg(params, "block_id")
	method := stringArg(params, "method")
	if method == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "block.method requires method", nil)
	}
	inner := mapArg(params, "params", "args")
	if inner == nil {
		inner = params
	}
	return s.invokeBlockMethod(ctx, cc, sessID, blockID, method, inner)
}

func (s *Server) invokeBlockMethod(ctx context.Context, cc *clientConn, sessID, blockID, method string, params map[string]any) (any, error) {
	s.mu.RLock()
	_, _, blk, err := s.resolveBlockLocked(sessID, blockID, cc)
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	cid := ""
	if cc != nil {
		cid = cc.id
	}
	return blk.runtime.HandleMethod(ctx, s, cid, method, params)
}

// --- Client, Actions & History Handlers ---

func (s *Server) rpcClientInspect(clientID string, cc *clientConn) (*protocol.ClientRecord, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if clientID == "" && cc != nil {
		clientID = cc.id
	}
	target, ok := s.clients[clientID]
	if !ok {
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("client %q not found", clientID), nil)
	}
	rec := target.toRecord()
	return &rec, nil
}

func (s *Server) rpcClientSetLabel(clientID, label string, cc *clientConn) (*protocol.ClientRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if clientID == "" && cc != nil {
		clientID = cc.id
	}
	target, ok := s.clients[clientID]
	if !ok {
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("client %q not found", clientID), nil)
	}
	target.info.Name = label
	rec := target.toRecord()
	return &rec, nil
}

func (s *Server) rpcClientKey(ctx context.Context, cc *clientConn, sessID string, params map[string]any) (any, error) {
	key := stringArg(params, "key")
	if key == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "missing key", nil)
	}
	if cc != nil && cc.matcher != nil {
		res := cc.matcher.Feed(key)
		switch res.Status {
		case config.MatchPending:
			return map[string]any{"status": "pending", "prefix": res.Prefix, "hints": res.Hints}, nil
		case config.MatchConsumed:
			return map[string]any{"status": "consumed", "mode": res.Mode}, nil
		case config.MatchAction:
			out, err := s.handleClientAction(ctx, cc, sessID, res.Action, res.Args)
			if err != nil {
				return nil, err
			}
			return map[string]any{"status": "action", "action": res.Action, "result": out}, nil
		}
	}
	// Pass through to focused terminal block.
	return s.invokeBlockMethod(ctx, cc, sessID, stringArg(params, "block_id"), client.MethodTerminalSendKey, map[string]any{"key": key})
}

func (s *Server) handleClientAction(ctx context.Context, cc *clientConn, sessID, action string, args map[string]any) (any, error) {
	if action == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "missing action", nil)
	}
	if args == nil {
		args = map[string]any{}
	}
	if cc != nil && cc.matcher != nil && cc.matcher.ApplyModeAction(action, args) {
		return map[string]any{"ok": true, "mode": cc.matcher.ActiveMode()}, nil
	}

	action, args = protocol.DirectionalAction(action, args)
	switch action {
	case "session.new", "session.create":
		return s.rpcSessionCreate(args, cc)
	case "session.rename":
		return s.rpcSessionRename(sessID, stringArg(args, "label", "name"), cc)
	case "tab.create", "window.new", "client.tab.new":
		return s.rpcWindowNew(sessID, args, cc)
	case "tab.close", "window.close", "client.tab.close":
		return s.rpcWindowClose(sessID, stringArg(args, "window_id"), cc)
	case "tab.next", "client.tab.next":
		return s.rpcWindowFocusStep(sessID, +1, cc)
	case "tab.prev", "tab.previous", "client.tab.prev", "client.tab.previous":
		return s.rpcWindowFocusStep(sessID, -1, cc)
	case "tab.rename", "window.rename", "client.tab.rename":
		label, ok := args["label"].(string)
		if !ok {
			return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "tab rename requires a string label", nil)
		}
		return s.rpcWindowRename(sessID, stringArg(args, "window_id"), label, cc)
	case "client.tab.move.backward":
		return s.moveWindow(sessID, "", -1, true, cc)
	case "client.tab.move.forward":
		return s.moveWindow(sessID, "", 1, true, cc)
	case "tab.move", "window.move", "client.tab.move":
		return s.rpcWindowMove(sessID, stringArg(args, "window_id"), intArg(args, "index"), cc)
	case "tab.select", "client.tab.select", "client.tab.goto":
		idx := intArg(args, "index")
		s.mu.RLock()
		sess, err := s.resolveSessionLocked(sessID, cc)
		var winID string
		if err == nil && idx >= 1 && idx <= len(sess.windows) {
			winID = sess.windows[idx-1].id
		}
		s.mu.RUnlock()
		if err != nil {
			return nil, err
		}
		if winID == "" {
			return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("window index %d out of range", idx), nil)
		}
		return s.rpcWindowFocus(sessID, winID, cc)
	case "pane.split":
		return s.rpcSplitNew(sessID, args, cc)
	case "pane.close":
		return s.rpcBlockClose(sessID, stringArg(args, "block_id"), cc)
	case "pane.zoom", "toggle_zoom":
		return s.rpcZoomBlock(sessID, stringArg(args, "block_id"), boolPtrArg(args, "force", "zoom"), cc)
	case "pane.resize":
		return s.rpcResizePane(sessID, args, cc)
	case "pane.balance":
		return s.rpcBalanceSplits(sessID, stringArg(args, "window_id"), cc)
	case "pane.undo_close", "undo_close":
		return s.rpcUndoClose(sessID, cc)
	case "pane.swap":
		return s.rpcSwapBlocks(sessID, stringArg(args, "first_block_id", "block_a"), stringArg(args, "second_block_id", "block_b"), cc)
	case "pane.swap_next":
		s.mu.RLock()
		sess, err := s.resolveSessionLocked(sessID, cc)
		var firstID, secondID string
		if err == nil {
			if w, _ := s.findWindowLocked(sess, sess.activeWindowID); w != nil && w.layout != nil && w.layout.Tiled != nil && w.layout.Tiled.Tree != nil {
				order := w.layout.Tiled.Tree.BlockOrder()
				if len(order) >= 2 {
					firstID = w.layout.FocusedBlockID
					if firstID == "" {
						firstID = order[0]
					}
					for i, id := range order {
						if id == firstID {
							secondID = order[(i+1)%len(order)]
							break
						}
					}
				}
			}
		}
		s.mu.RUnlock()
		if err != nil {
			return nil, err
		}
		if firstID == "" || secondID == "" {
			return map[string]any{"ok": false, "reason": "need at least 2 tiled panes"}, nil
		}
		return s.rpcSwapBlocks(sessID, firstID, secondID, cc)
	case "pane.float":
		return s.rpcFloatBlock(sessID, args, cc)
	case "pane.clear", "weft.terminal.clear":
		return s.invokeBlockMethod(ctx, cc, sessID, stringArg(args, "block_id"), "weft.terminal.clear", args)
	case "pane.reset", "weft.terminal.reset":
		return s.invokeBlockMethod(ctx, cc, sessID, stringArg(args, "block_id"), "weft.terminal.reset", args)
	case "pane.focus_next":
		return s.rpcFocusPaneStep(sessID, +1, cc)
	case "pane.focus_previous":
		return s.rpcFocusPaneStep(sessID, -1, cc)
	case "pane.focus":
		dir := strings.ToLower(stringArg(args, "direction"))
		switch dir {
		case "next":
			return s.rpcFocusPaneStep(sessID, +1, cc)
		case "prev", "previous":
			return s.rpcFocusPaneStep(sessID, -1, cc)
		default:
			return s.rpcFocusDirection(sessID, dir, cc)
		}
	}

	// Check Lua custom actions defined in init.lua.
	if snap := s.cfgMgr.Snapshot(); snap != nil {
		if spec, ok := snap.Actions[action]; ok && spec.HasRunner {
			var winID, blkID string
			s.mu.RLock()
			if sess, err := s.resolveSessionLocked(sessID, cc); err == nil {
				if w, _ := s.findWindowLocked(sess, sess.activeWindowID); w != nil {
					winID = w.id
					blkID = w.layout.FocusedBlockID
				}
			}
			s.mu.RUnlock()
			cid := ""
			if cc != nil {
				cid = cc.id
			}
			bridge := config.HostBridge{
				Call: func(method string, p map[string]any) (any, error) {
					raw, _ := segjson.Marshal(p)
					return s.dispatchRPC(ctx, cc, &protocol.Message{
						Type:      protocol.MessageTypeRequest,
						Method:    method,
						SessionID: sessID,
						Params:    raw,
					})
				},
				Queue: func(act string, a map[string]any) {
					_, _ = s.handleClientAction(ctx, cc, sessID, act, a)
				},
			}
			if err := s.cfgMgr.ExecuteLuaAction(action, config.ActionContext{
				SessionID: sessID,
				TabID:     winID,
				PaneID:    blkID,
				ClientID:  cid,
			}, args, bridge); err != nil {
				return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
			}
			return map[string]any{"ok": true, "action": action}, nil
		}
	}

	return nil, protocol.NewRPCError(protocol.ErrCodeUnsupported, fmt.Sprintf("unknown action %q", action), nil)
}

func (s *Server) rpcClientPerform(ctx context.Context, caller *clientConn, sessID string, params map[string]any) (any, error) {
	targetID := stringArg(params, "client_id")
	action := stringArg(params, "action")
	args := mapArg(params, "args")
	if targetID == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "client.perform requires client_id", nil)
	}
	if action == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "client.perform requires action", nil)
	}

	s.mu.RLock()
	target, ok := s.clients[targetID]
	s.mu.RUnlock()
	if !ok {
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("client %q not found", targetID), nil)
	}
	if caller != nil && caller.id == target.id {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "cannot client.perform onto self", nil)
	}

	reqID := fmt.Sprintf("perf-%d", s.eventSeq.Add(1))
	ch := make(chan clientReplyPayload, 1)
	s.mu.Lock()
	s.pendingReplies[reqID] = &pendingClientReply{ch: ch}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.pendingReplies, reqID)
		s.mu.Unlock()
	}()

	reqMsg, err := protocol.NewRequest(reqID, client.MethodClientPerform, sessID, client.ClientPerformRequest{
		RequestID: reqID,
		SessionID: sessID,
		Action:    action,
		Args:      args,
	})
	if err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
	}
	target.send(reqMsg)

	waitCtx := ctx
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}

	select {
	case rep := <-ch:
		if rep.err != nil {
			return nil, rep.err
		}
		if len(rep.result) == 0 {
			return map[string]any{"ok": true}, nil
		}
		var out any
		if err := segjson.Unmarshal(rep.result, &out); err != nil {
			return string(rep.result), nil
		}
		return out, nil
	case <-waitCtx.Done():
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, "timed out waiting for client reply", nil)
	}
}

func (s *Server) rpcClientReply(params map[string]any) (any, error) {
	reqID := stringArg(params, "request_id")
	if reqID == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "client.reply requires request_id", nil)
	}
	var payload clientReplyPayload
	if rawErr, ok := params["error"]; ok && rawErr != nil {
		if b, err := segjson.Marshal(rawErr); err == nil {
			var rpcErr protocol.RPCError
			if segjson.Unmarshal(b, &rpcErr) == nil && rpcErr.Message != "" {
				payload.err = &rpcErr
			}
		}
	}
	if rawRes, ok := params["result"]; ok && rawRes != nil {
		payload.result, _ = segjson.Marshal(rawRes)
	}
	s.deliverClientReply(reqID, payload)
	return map[string]any{"ok": true}, nil
}

func (s *Server) deliverClientReply(reqID string, payload clientReplyPayload) {
	s.mu.Lock()
	pending, ok := s.pendingReplies[reqID]
	if ok {
		delete(s.pendingReplies, reqID)
	}
	s.mu.Unlock()
	if ok && pending != nil {
		select {
		case pending.ch <- payload:
		default:
		}
	}
}

func (s *Server) rpcActionsList() []protocol.ActionSpec {
	actions := []protocol.ActionSpec{
		{Name: "tab.create", Description: "Create a new window tab"},
		{Name: "tab.close", Description: "Close the active window tab"},
		{Name: "tab.next", Description: "Focus next window tab"},
		{Name: "tab.prev", Description: "Focus previous window tab"},
		{Name: "tab.select", Description: "Select window tab by 1-based index"},
		{Name: "pane.split", Description: "Split the focused pane"},
		{Name: "pane.close", Description: "Close the focused pane"},
		{Name: "pane.focus", Description: "Move focus to another pane"},
		{Name: "pane.zoom", Description: "Toggle zoom on the focused pane"},
		{Name: "pane.resize", Description: "Resize the focused pane"},
		{Name: "pane.balance", Description: "Balance split ratios evenly"},
		{Name: "pane.undo_close", Description: "Restore the most recently closed pane or window"},
	}
	actions = append(actions, protocol.LayoutActions()...)
	if snap := s.cfgMgr.Snapshot(); snap != nil {
		for _, a := range snap.Actions {
			actions = append(actions, protocol.ActionSpec{
				Name:        a.Name,
				Description: a.Description,
			})
		}
	}
	return actions
}

func (s *Server) rpcUndoClose(sessID string, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.Unlock()
		return nil, err
	}
	if len(sess.undoStack) == 0 {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "nothing to undo", nil)
	}
	entry := sess.undoStack[len(sess.undoStack)-1]
	sess.undoStack = sess.undoStack[:len(sess.undoStack)-1]
	sid := sess.id
	activeWinID := sess.activeWindowID
	s.mu.Unlock()

	if entry.wasWindow {
		if _, err := s.rpcWindowNew(sid, map[string]any{
			"label":   entry.windowLabel,
			"creator": entry.creator,
			"host_id": entry.hostID,
			"command": entry.command,
			"dir":     entry.dir,
			"env":     entry.env,
		}, cc); err != nil {
			return nil, err
		}
	} else {
		targetWin := entry.windowID
		if targetWin == "" {
			targetWin = activeWinID
		}
		if _, err := s.rpcBlockNew(sid, map[string]any{
			"window_id": targetWin,
			"label":     entry.blockLabel,
			"creator":   entry.creator,
			"flavor":    entry.flavor,
			"host_id":   entry.hostID,
			"command":   entry.command,
			"dir":       entry.dir,
			"env":       entry.env,
		}, cc); err != nil {
			return nil, err
		}
	}

	return s.rpcSessionView(sid, cc)
}

func (s *Server) rpcFocusHistoryReverse(sessID string, cc *clientConn) (*protocol.SessionView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		return nil, err
	}
	for len(sess.focusHistory) > 0 {
		entry := sess.focusHistory[len(sess.focusHistory)-1]
		sess.focusHistory = sess.focusHistory[:len(sess.focusHistory)-1]
		w, _ := s.findWindowLocked(sess, entry.windowID)
		if w == nil {
			continue
		}
		if entry.blockID != "" && w.layout.FindLayer(entry.blockID) == nil {
			continue
		}
		sess.activeWindowID = w.id
		if entry.blockID != "" {
			w.layout.FocusedBlockID = entry.blockID
		}
		s.touchSessionLocked(sess)
		v := s.sessionViewLocked(sess)
		return &v, nil
	}
	return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, "focus history is empty", nil)
}

// --- Hosts RPCs ---

func (s *Server) rpcHostsList() []protocol.HostConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := make([]protocol.HostConfig, 0, len(s.hosts))
	for _, h := range s.hosts {
		list = append(list, h)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

func (s *Server) rpcHostsPut(raw json.RawMessage) (*protocol.HostConfig, error) {
	var host protocol.HostConfig
	if err := segjson.Unmarshal(raw, &host); err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("invalid host config: %v", err), nil)
	}
	if host.Name == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "host name is required", nil)
	}
	if host.HostID == "" {
		host.HostID = protocol.NewHostID()
	}
	s.mu.Lock()
	s.hosts[host.HostID] = host
	err := s.saveHostsLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
	}
	return &host, nil
}

func (s *Server) rpcHostsRemove(hostID string) (any, error) {
	if hostID == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "host_id is required", nil)
	}
	s.mu.Lock()
	_, ok := s.hosts[hostID]
	if ok {
		delete(s.hosts, hostID)
		_ = s.saveHostsLocked()
	}
	s.mu.Unlock()
	if !ok {
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("host %q not found", hostID), nil)
	}
	return map[string]any{"removed": hostID}, nil
}

// --- Data Streams, API Introspection & Targets ---

func (s *Server) rpcDataConnect(cc *clientConn, blockID, proto string) (any, error) {
	if proto == "" {
		proto = protocol.ProtocolTerminalMirrorV1
	}
	if proto != protocol.ProtocolTerminalMirrorV1 && proto != protocol.ProtocolDataBytesV1 {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, fmt.Sprintf("unsupported stream protocol %q", proto), nil)
	}
	s.mu.RLock()
	_, _, blk, err := s.resolveBlockLocked("", blockID, cc)
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	cid := ""
	if cc != nil {
		cid = cc.id
	}
	ticket := s.registerTicket(&streamTicket{
		protocol: proto,
		kind:     ticketKindMirror,
		blockID:  blk.id,
		clientID: cid,
	})
	return map[string]any{"ticket": ticket, "protocol": proto, "block_id": blk.id}, nil
}

func (s *Server) rpcAPIDescribe(method string) (*protocol.MethodDoc, error) {
	if doc, ok := builtinMethodDocsByName[method]; ok {
		cp := doc
		return &cp, nil
	}
	return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("method %q not found", method), nil)
}

func (s *Server) rpcTargetResolve(cc *clientConn, params map[string]any) (any, error) {
	kind := strings.ToLower(stringArg(params, "kind"))
	query := stringArg(params, "query", "target")
	sessID := stringArg(params, "session_id")

	s.mu.RLock()
	defer s.mu.RUnlock()

	switch kind {
	case "session":
		sess, err := s.resolveSessionLocked(query, cc)
		if err != nil {
			return nil, err
		}
		return map[string]any{"kind": "session", "session_id": sess.id, "label": sess.label}, nil
	case "window":
		sess, err := s.resolveSessionLocked(sessID, cc)
		if err != nil {
			return nil, err
		}
		w, _ := s.findWindowLocked(sess, query)
		if w == nil {
			return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("window %q not found", query), nil)
		}
		return map[string]any{"kind": "window", "session_id": sess.id, "window_id": w.id, "label": w.label}, nil
	default:
		sess, w, blk, err := s.resolveBlockLocked(sessID, query, cc)
		if err != nil {
			return nil, err
		}
		return map[string]any{"kind": "block", "session_id": sess.id, "window_id": w.id, "block_id": blk.id, "label": blk.label}, nil
	}
}

func (s *Server) rpcTargetComplete(params map[string]any) (any, error) {
	kind := strings.ToLower(stringArg(params, "kind"))
	prefix := strings.ToLower(stringArg(params, "prefix"))

	s.mu.RLock()
	defer s.mu.RUnlock()

	var items []string
	switch kind {
	case "session":
		for _, id := range s.sessionOrder {
			sess := s.sessions[id]
			if prefix == "" || strings.HasPrefix(strings.ToLower(sess.id), prefix) || strings.HasPrefix(strings.ToLower(sess.label), prefix) {
				if sess.label != "" {
					items = append(items, sess.label)
				}
				items = append(items, sess.id)
			}
		}
	case "block":
		for _, b := range s.blocks {
			if prefix == "" || strings.HasPrefix(strings.ToLower(b.id), prefix) || strings.HasPrefix(strings.ToLower(b.label), prefix) {
				if b.label != "" {
					items = append(items, b.label)
				}
				items = append(items, b.id)
			}
		}
	case "client":
		for _, cc := range s.clients {
			if prefix == "" || strings.HasPrefix(strings.ToLower(cc.id), prefix) || strings.HasPrefix(strings.ToLower(cc.info.Name), prefix) {
				if cc.info.Name != "" {
					items = append(items, cc.info.Name)
				}
				items = append(items, cc.id)
			}
		}
	}
	sort.Strings(items)
	return map[string]any{"completions": items}, nil
}

func (s *Server) methodDocs() []protocol.MethodDoc {
	out := make([]protocol.MethodDoc, len(builtinMethodDocs))
	copy(out, builtinMethodDocs)
	return out
}

var builtinMethodDocsByName = func() map[string]protocol.MethodDoc {
	m := make(map[string]protocol.MethodDoc, len(builtinMethodDocs))
	for _, d := range builtinMethodDocs {
		m[d.Name] = d
	}
	return m
}()

var builtinMethodDocs = []protocol.MethodDoc{
	{Name: client.MethodWhoAmI, Category: "server", Summary: "Return caller client identity and principal"},
	{Name: "server.whoami", Category: "server", Summary: "Alias of whoami"},
	{Name: client.MethodServerStatus, Category: "server", Summary: "Return server health, listeners, and resource counts"},
	{Name: client.MethodServerVersion, Category: "server", Summary: "Return server build and protocol version"},
	{Name: client.MethodServerStop, Category: "server", Summary: "Gracefully stop the Weft server daemon"},
	{Name: client.MethodPairingOpen, Category: "pairing", Summary: "Open a time-bounded QR/code device pairing session"},
	{Name: client.MethodPairingStatus, Category: "pairing", Summary: "Inspect current pairing window, pending request, and paired devices"},
	{Name: client.MethodPairingConfirm, Category: "pairing", Summary: "Approve a pending device pairing request and mint its token"},
	{Name: client.MethodPairingReject, Category: "pairing", Summary: "Reject a pending device pairing request"},
	{Name: client.MethodPairingClose, Category: "pairing", Summary: "Close any open device pairing session"},
	{Name: client.MethodPairingList, Category: "pairing", Summary: "List paired remote devices"},
	{Name: client.MethodPairingRemove, Category: "pairing", Summary: "Revoke a paired device token and disconnect its live sessions"},
	{Name: client.MethodConfigReload, Category: "config", Summary: "Reload Lua configuration from disk"},
	{Name: client.MethodBootstrap, Category: "session", Summary: "Initialize client connection, keymap, and active session"},
	{Name: client.MethodSessionList, Category: "session", Summary: "List all active sessions"},
	{Name: client.MethodSessionCreate, Category: "session", Summary: "Create a new session with an initial window and block"},
	{Name: client.MethodSessionDestroy, Category: "session", Summary: "Destroy a session and close all its blocks"},
	{Name: client.MethodSessionView, Category: "session", Summary: "Fetch full snapshot of a session"},
	{Name: client.MethodSessionAttach, Category: "session", Summary: "Attach client to a session event stream"},
	{Name: client.MethodSessionAttachA, Category: "session", Summary: "Attach client to all sessions"},
	{Name: client.MethodSessionDetach, Category: "session", Summary: "Detach client from session(s)"},
	{Name: client.MethodSessionRename, Category: "session", Summary: "Set a session label"},
	{Name: client.MethodSessionMove, Category: "session", Summary: "Reorder a session by index"},
	{Name: client.MethodWindowNew, Category: "window", Summary: "Create a new window tab in a session"},
	{Name: client.MethodWindowClose, Category: "window", Summary: "Close a window and its blocks"},
	{Name: client.MethodWindowFocus, Category: "window", Summary: "Focus a window"},
	{Name: client.MethodWindowFocusNext, Category: "window", Summary: "Focus next window in session"},
	{Name: client.MethodWindowFocusPrev, Category: "window", Summary: "Focus previous window in session"},
	{Name: client.MethodWindowRename, Category: "window", Summary: "Set a window label"},
	{Name: client.MethodWindowMove, Category: "window", Summary: "Reorder a window within its session"},
	{Name: client.MethodWindowTransfer, Category: "window", Summary: "Transfer a window to another session"},
	{Name: client.MethodSplitNew, Category: "layout", Summary: "Split a pane in a direction"},
	{Name: client.MethodSplitBalance, Category: "layout", Summary: "Balance split tree ratios evenly"},
	{Name: client.MethodBlockNew, Category: "block", Summary: "Create a new block in a window"},
	{Name: client.MethodBlockClose, Category: "block", Summary: "Close a block"},
	{Name: client.MethodBlockFocus, Category: "layout", Summary: "Focus a block"},
	{Name: client.MethodPaneFocusDirection, Category: "layout", Summary: "Move focus geometrically (left/right/up/down)"},
	{Name: client.MethodPaneFocusNext, Category: "layout", Summary: "Focus next pane"},
	{Name: client.MethodPaneFocusPrev, Category: "layout", Summary: "Focus previous pane"},
	{Name: client.MethodPaneResize, Category: "layout", Summary: "Resize a split pane"},
	{Name: client.MethodBlockZoom, Category: "layout", Summary: "Toggle or set zoom on a block"},
	{Name: client.MethodBlockSwap, Category: "layout", Summary: "Swap two blocks in a split tree"},
	{Name: client.MethodBlockMove, Category: "layout", Summary: "Move a block beside another block or to another window"},
	{Name: client.MethodBlockDetach, Category: "layout", Summary: "Detach a block into its own window"},
	{Name: client.MethodBlockFloat, Category: "layout", Summary: "Move a tiled block into a floating layer"},
	{Name: client.MethodBlockRename, Category: "block", Summary: "Set a block label"},
	{Name: client.MethodBlockDescribe, Category: "block", Summary: "Describe a block's live state"},
	{Name: client.MethodBlockList, Category: "block", Summary: "List blocks in a session"},
	{Name: client.MethodBlockTypes, Category: "block", Summary: "List registered block creators"},
	{Name: "block.event", Category: "block", Summary: "Dispatch an event to a block"},
	{Name: "block.method", Category: "block", Summary: "Invoke a typed method on a block"},
	{Name: client.MethodLayerNew, Category: "layout", Summary: "Create a new floating layer"},
	{Name: client.MethodLayerResize, Category: "layout", Summary: "Resize a floating layer"},
	{Name: client.MethodLayerRaise, Category: "layout", Summary: "Raise a floating layer in Z-order"},
	{Name: client.MethodLayerLower, Category: "layout", Summary: "Lower a floating layer in Z-order"},
	{Name: client.MethodLayerSetState, Category: "layout", Summary: "Minimize or restore a floating layer"},
	{Name: client.MethodLayerClose, Category: "layout", Summary: "Close a floating layer"},
	{Name: client.MethodTerminalWrite, Category: "terminal", Summary: "Write bytes to a terminal block"},
	{Name: client.MethodTerminalSendKey, Category: "terminal", Summary: "Send a named key to a terminal block"},
	{Name: client.MethodTerminalFormat, Category: "terminal", Summary: "Capture screen or scrollback in plain/ansi/html/json format"},
	{Name: client.MethodTerminalClear, Category: "terminal", Summary: "Clear terminal scrollback and screen above cursor"},
	{Name: client.MethodTerminalReset, Category: "terminal", Summary: "Reset terminal emulator state"},
	{Name: client.MethodTerminalResize, Category: "terminal", Summary: "Resize terminal grid with owner negotiation"},
	{Name: client.MethodTerminalSize, Category: "terminal", Summary: "Query terminal grid size"},
	{Name: client.MethodTerminalModes, Category: "terminal", Summary: "Query terminal modes"},
	{Name: client.MethodTerminalPwd, Category: "terminal", Summary: "Query terminal working directory"},
	{Name: client.MethodTerminalTitle, Category: "terminal", Summary: "Query terminal title"},
	{Name: client.MethodTerminalPorts, Category: "terminal", Summary: "List listening ports for a terminal block"},
	{Name: client.MethodServerPorts, Category: "server", Summary: "List listening ports owned by terminal blocks on this server host"},
	{Name: client.MethodTerminalProcess, Category: "terminal", Summary: "Inspect processes in a terminal block"},
	{Name: client.MethodTerminalProgramStatus, Category: "terminal", Summary: "Query OSC 7501 program status"},
	{Name: client.MethodTerminalResumeRecords, Category: "terminal", Summary: "Query OSC 7577 resume records"},
	{Name: "weft.fs.download_begin", Category: "fs", Streaming: true, Summary: "Begin tar download stream"},
	{Name: "weft.fs.upload_begin", Category: "fs", Streaming: true, Summary: "Begin tar upload stream"},
	{Name: "weft.tunnel.dial", Category: "tunnel", Streaming: true, Summary: "Dial a TCP/Unix target over a binary stream"},
	{Name: "weft.tunnel.listen", Category: "tunnel", Streaming: true, Summary: "Listen on a server TCP/Unix address for reverse forwarding"},
	{Name: "weft.tunnel.info", Category: "tunnel", Summary: "List active tunnel listeners"},
	{Name: client.MethodClientList, Category: "client", Summary: "List connected clients"},
	{Name: client.MethodClientInspect, Category: "client", Summary: "Inspect a connected client"},
	{Name: client.MethodClientSetLabel, Category: "client", Summary: "Set a connected client's label"},
	{Name: client.MethodClientKeymap, Category: "client", Summary: "Return active keymap modes and bindings"},
	{Name: client.MethodClientAction, Category: "client", Summary: "Execute a server or Lua action"},
	{Name: "client.key", Category: "client", Summary: "Feed a key through the client keymap matcher"},
	{Name: client.MethodClientPerform, Category: "client", Summary: "Dispatch a reverse RPC action to a connected client"},
	{Name: client.MethodClientReply, Category: "client", Summary: "Reply to a server-dispatched client.perform request"},
	{Name: client.MethodUndoClose, Category: "history", Summary: "Restore the most recently closed block or window"},
	{Name: client.MethodFocusHistoryReverse, Category: "history", Summary: "Step back in session focus history"},
	{Name: client.MethodHostList, Category: "hosts", Summary: "List saved remote host configurations"},
	{Name: client.MethodHostPut, Category: "hosts", Summary: "Add or update a remote host configuration"},
	{Name: client.MethodHostRemove, Category: "hosts", Summary: "Remove a remote host configuration"},
	{Name: client.MethodDataConnect, Category: "stream", Streaming: true, Summary: "Allocate a one-time binary stream ticket"},
	{Name: client.MethodAPIList, Category: "help", Summary: "List all JSON-RPC methods"},
	{Name: "help.all", Category: "help", Summary: "List all JSON-RPC methods (alias of api.list)"},
	{Name: client.MethodAPIDescribe, Category: "help", Summary: "Describe a specific JSON-RPC method"},
	{Name: "target.resolve", Category: "target", Summary: "Resolve a target identifier or label"},
	{Name: "target.complete", Category: "target", Summary: "Return completion candidates for targets"},
}

func toRPCError(err error) *protocol.RPCError {
	if err == nil {
		return nil
	}
	var rpcErr *protocol.RPCError
	if errors.As(err, &rpcErr) {
		return rpcErr
	}
	return protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
}
