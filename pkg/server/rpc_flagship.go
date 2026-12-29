package server

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-terminal/pkg/config"
	"github.com/nsgo-dev/nsgo-terminal/pkg/layout"
	"github.com/nsgo-dev/nsgo-terminal/pkg/protocol"
	segjson "github.com/segmentio/encoding/json"
)

func (s *Server) recipesDir() string {
	if s.stateDir != "" {
		return filepath.Join(s.stateDir, "recipes")
	}
	return config.DefaultRecipesDir()
}

func (s *Server) rpcAgentMessage(sessID string, params map[string]any, cc *clientConn) (any, error) {
	targetID := strings.TrimSpace(stringArg(params, "target_id", "block_id"))
	text := strings.TrimSpace(stringArg(params, "text", "message"))
	if targetID == "" || text == "" {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "target_id and text are required", nil)
	}
	from := strings.TrimSpace(stringArg(params, "from"))
	if from == "" {
		from = clientIDOf(cc)
	}
	replyTo := strings.TrimSpace(stringArg(params, "reply_to"))
	submit := boolArg(params, "submit")

	s.mu.Lock()
	entry := s.blocks[targetID]
	if entry == nil {
		if _, _, blk, err := s.resolveBlockLocked(sessID, targetID, cc); err == nil && blk != nil {
			entry = blk
			targetID = blk.id
		}
	}
	if entry == nil {
		s.mu.Unlock()
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("block %q not found", targetID), nil)
	}
	s.agentMsgSeq++
	msg := protocol.AgentMessage{
		ID:        fmt.Sprintf("msg_%d", s.agentMsgSeq),
		From:      from,
		TargetID:  targetID,
		ReplyTo:   replyTo,
		Text:      text,
		CreatedAt: time.Now().UTC(),
	}
	s.agentInbox[targetID] = append(s.agentInbox[targetID], msg)
	if len(s.agentInbox[targetID]) > 128 {
		s.agentInbox[targetID] = s.agentInbox[targetID][len(s.agentInbox[targetID])-128:]
	}
	sid, wid := entry.sessionID, entry.windowID
	rt := entry.runtime
	s.mu.Unlock()

	if submit {
		if tb, ok := rt.(*TerminalBlock); ok {
			_, _, _ = tb.QueuePrompt(text, "agent:"+from, false)
		}
	}

	raw, _ := segjson.Marshal(msg)
	s.publishEvent(protocol.Event{
		Type:           "agent.message",
		SessionID:      sid,
		WindowID:       wid,
		BlockID:        targetID,
		OriginClientID: clientIDOf(cc),
		Data:           raw,
	})
	return msg, nil
}

func (s *Server) rpcAgentInbox(params map[string]any) (any, error) {
	targetID := strings.TrimSpace(stringArg(params, "target_id", "block_id"))
	unreadOnly := boolArg(params, "unread_only")
	markRead := boolArg(params, "mark_read")

	s.mu.Lock()
	defer s.mu.Unlock()

	out := make([]protocol.AgentMessage, 0)
	collect := func(bid string) {
		msgs := s.agentInbox[bid]
		for i := range msgs {
			if unreadOnly && msgs[i].Read {
				continue
			}
			out = append(out, msgs[i])
			if markRead {
				msgs[i].Read = true
			}
		}
		s.agentInbox[bid] = msgs
	}
	if targetID != "" {
		collect(targetID)
	} else {
		for bid := range s.agentInbox {
			collect(bid)
		}
	}
	return map[string]any{"messages": out, "count": len(out)}, nil
}

func (s *Server) rpcRecipeList() (any, error) {
	recipes, err := config.LoadRecipes(s.recipesDir())
	if err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
	}
	return map[string]any{"recipes": recipes}, nil
}

func (s *Server) rpcRecipeSave(sessID string, params map[string]any, cc *clientConn) (any, error) {
	name := strings.TrimSpace(stringArg(params, "name"))
	desc := strings.TrimSpace(stringArg(params, "description"))
	if _, err := config.ValidateRecipeName(name); err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, err.Error(), nil)
	}
	s.mu.RLock()
	sess, err := s.resolveSessionLocked(sessID, cc)
	if err != nil {
		s.mu.RUnlock()
		return nil, err
	}
	recipe := config.Recipe{
		Name:        name,
		Description: desc,
	}
	for _, w := range sess.windows {
		rw := config.RecipeWindow{Label: w.label}
		if w.layout != nil && w.layout.Tiled != nil && w.layout.Tiled.Tree != nil {
			rw.Tree = s.recipeNodeLocked(w.layout.Tiled.Tree.Root)
		}
		recipe.Windows = append(recipe.Windows, rw)
	}
	s.mu.RUnlock()

	path, err := config.SaveRecipe(s.recipesDir(), recipe)
	if err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
	}
	return map[string]any{"recipe": recipe, "path": path}, nil
}

func (s *Server) recipeNodeLocked(n *layout.Node) *config.RecipeNode {
	if n == nil {
		return nil
	}
	if n.IsLeaf() {
		leaf := &config.RecipeNode{Flavor: "terminal"}
		if entry := s.blocks[n.BlockID]; entry != nil {
			leaf.Label = entry.label
			leaf.Dir = entry.dir
			leaf.Flavor = entry.flavor
			if len(entry.command) > 0 {
				leaf.Command = append([]string(nil), entry.command...)
			}
			v := entry.toView()
			if v.Pwd != "" {
				leaf.Dir = v.Pwd
			}
			leaf.URL = v.URL
			leaf.Path = v.FilePath
		}
		return leaf
	}
	return &config.RecipeNode{
		Axis:   string(n.Axis),
		Ratio:  n.Ratio,
		First:  s.recipeNodeLocked(n.First),
		Second: s.recipeNodeLocked(n.Second),
	}
}

func (s *Server) rpcRecipeOpen(sessID string, params map[string]any, cc *clientConn) (any, error) {
	name := strings.TrimSpace(stringArg(params, "name"))
	dirOverride := strings.TrimSpace(stringArg(params, "dir", "cwd"))
	recipe, ok, err := config.GetRecipe(s.recipesDir(), name)
	if err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeInternal, err.Error(), nil)
	}
	if !ok {
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, fmt.Sprintf("recipe %q not found", name), nil)
	}
	if len(recipe.Windows) == 0 {
		return nil, protocol.NewRPCError(protocol.ErrCodeInvalidArgument, "recipe has no windows", nil)
	}

	// Create a new session if requested or if no session exists.
	var targetSessID string
	newSession := boolArg(params, "new_session")
	if !newSession {
		s.mu.RLock()
		if sess, err := s.resolveSessionLocked(sessID, cc); err == nil {
			targetSessID = sess.id
		}
		s.mu.RUnlock()
	}

	var firstView *protocol.SessionView
	for wIdx, rw := range recipe.Windows {
		firstLeaf := recipeLeftmostLeaf(rw.Tree)
		wDir := dirOverride
		if wDir == "" && firstLeaf != nil {
			wDir = firstLeaf.Dir
		}
		var winID, rootBlkID string
		if targetSessID == "" {
			sv, err := s.rpcSessionCreate(map[string]any{
				"label": recipe.Name,
				"dir":   wDir,
			}, cc)
			if err != nil {
				return nil, err
			}
			firstView = sv
			targetSessID = sv.SessionID
			if len(sv.Windows) > 0 {
				winID = sv.Windows[0].WindowID
				rootBlkID = sv.Windows[0].FocusedBlockID
				if rw.Label != "" {
					_, _ = s.rpcWindowRename(targetSessID, winID, rw.Label, cc)
				}
			}
		} else if wIdx > 0 || !newSession {
			wParams := map[string]any{
				"label": rw.Label,
				"dir":   wDir,
			}
			if firstLeaf != nil {
				if firstLeaf.Flavor != "" && firstLeaf.Flavor != "terminal" {
					wParams["flavor"] = firstLeaf.Flavor
				}
				if len(firstLeaf.Command) > 0 {
					wParams["command"] = firstLeaf.Command
				}
				wParams["args"] = recipeLeafArgs(firstLeaf)
			}
			wv, err := s.rpcWindowNew(targetSessID, wParams, cc)
			if err != nil {
				return nil, err
			}
			winID = wv.WindowID
			rootBlkID = wv.FocusedBlockID
		}
		if rootBlkID != "" && rw.Tree != nil {
			s.applyRecipeSplits(targetSessID, rootBlkID, rw.Tree, dirOverride, cc)
		}
	}

	s.mu.RLock()
	if sess := s.sessions[targetSessID]; sess != nil {
		v := s.sessionViewLocked(sess)
		firstView = &v
	}
	s.mu.RUnlock()
	return firstView, nil
}

func recipeLeftmostLeaf(n *config.RecipeNode) *config.RecipeNode {
	if n == nil {
		return nil
	}
	if n.First == nil && n.Second == nil {
		return n
	}
	return recipeLeftmostLeaf(n.First)
}

func recipeLeafArgs(n *config.RecipeNode) map[string]any {
	args := map[string]any{}
	if n == nil {
		return args
	}
	if n.URL != "" {
		args["url"] = n.URL
	}
	if n.Path != "" {
		args["path"] = n.Path
	}
	return args
}

func (s *Server) applyRecipeSplits(sessID, anchorBlockID string, node *config.RecipeNode, dirOverride string, cc *clientConn) {
	if node == nil || (node.First == nil && node.Second == nil) {
		return
	}
	dir := "right"
	if strings.EqualFold(node.Axis, string(layout.AxisVertical)) {
		dir = "below"
	}
	second := recipeLeftmostLeaf(node.Second)
	cwd := dirOverride
	if cwd == "" && second != nil {
		cwd = second.Dir
	}
	params := map[string]any{
		"target_block_id": anchorBlockID,
		"direction":       dir,
		"dir":             cwd,
	}
	if second != nil {
		if second.Label != "" {
			params["label"] = second.Label
		}
		if second.Flavor != "" && second.Flavor != "terminal" {
			params["flavor"] = second.Flavor
		}
		if len(second.Command) > 0 {
			params["command"] = second.Command
		}
		if args := recipeLeafArgs(second); len(args) > 0 {
			params["args"] = args
		}
	}
	if node.Ratio > 0.05 && node.Ratio < 0.95 {
		params["ratio"] = node.Ratio
	}
	bv, err := s.rpcSplitNew(sessID, params, cc)
	if err != nil || bv == nil {
		return
	}
	s.applyRecipeSplits(sessID, anchorBlockID, node.First, dirOverride, cc)
	s.applyRecipeSplits(sessID, bv.BlockID, node.Second, dirOverride, cc)
}

func (s *Server) rpcRecipeDelete(params map[string]any) (any, error) {
	name := strings.TrimSpace(stringArg(params, "name"))
	if err := config.DeleteRecipe(s.recipesDir(), name); err != nil {
		return nil, protocol.NewRPCError(protocol.ErrCodeNotFound, err.Error(), nil)
	}
	return map[string]any{"deleted": name}, nil
}
