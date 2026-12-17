package runtime

import (
	"context"
	"errors"

	"github.com/JonZhang3/hearth/apps/desktop/internal/runtime/providers/codex"
)

// codexHistoryFrameLimit bounds one turn that Codex can only return whole.
const codexHistoryFrameLimit = 128 << 20

// codexHistoryGap stands in a turn for items that were too large to read.
const codexHistoryGap = "hearthHistoryGap"

type codexHistoryRequest func(ctx context.Context, method string, params, result any) error

// codexHistoryReader reads a thread's turns in pages. Codex always sends
// generated images inline, so a page that exceeds the Client's message limit is
// read again in smaller pages, then one item at a time.
type codexHistoryReader struct {
	request codexHistoryRequest
	id      string
	// wide connects to a Client that accepts codexHistoryFrameLimit.
	wide func(context.Context) (codexHistoryRequest, error)
	// release drops data that a page need not keep once it was read.
	release func(item map[string]any)
}

func (r *codexHistoryReader) read(ctx context.Context) ([]any, map[string]any, error) {
	var reply struct{ Thread map[string]any }
	if err := r.request(ctx, "thread/read", map[string]any{"threadId": r.id}, &reply); err != nil {
		return nil, nil, err
	}
	thread := reply.Thread
	if thread == nil || thread["id"] != r.id {
		return nil, nil, errors.New("Invalid Codex history identity.")
	}
	if thread["historyMode"] != "paginated" {
		reply.Thread = nil
		err := r.request(ctx, "thread/read", map[string]any{"threadId": r.id, "includeTurns": true}, &reply)
		if err == nil {
			turns, ok := reply.Thread["turns"].([]any)
			if !ok || reply.Thread["id"] != r.id {
				return nil, nil, errors.New("Invalid Codex history response.")
			}
			r.releaseTurns(turns)
			return turns, reply.Thread, nil
		}
		if !errors.Is(err, codex.ErrResponseTooLarge) {
			return nil, nil, err
		}
	}
	turns, err := r.turns(ctx)
	return turns, thread, err
}

type codexHistoryPage struct {
	Data       []any
	NextCursor string
}

func (r *codexHistoryReader) turnPage(ctx context.Context, send codexHistoryRequest, view, cursor string, limit int) (codexHistoryPage, error) {
	var page codexHistoryPage
	request := map[string]any{"threadId": r.id, "itemsView": view, "sortDirection": "asc", "limit": limit}
	if cursor != "" {
		request["cursor"] = cursor
	}
	err := send(ctx, "thread/turns/list", request, &page)
	return page, err
}

func (r *codexHistoryReader) turns(ctx context.Context) ([]any, error) {
	cursors := map[string]bool{}
	var turns []any
	positions := map[string]int{}
	cursor, limit := "", 10
	for {
		page, err := r.turnPage(ctx, r.request, "full", cursor, limit)
		if errors.Is(err, codex.ErrResponseTooLarge) {
			if limit > 1 {
				limit = smallerCodexPage(limit)
				continue
			}
			page, err = r.largeTurn(ctx, cursor)
		}
		if err != nil {
			return nil, err
		}
		if page.Data == nil || cursors[page.NextCursor] || len(turns)+len(page.Data) > maxHistoryItems {
			return nil, errors.New("Invalid or oversized Codex history pagination.")
		}
		r.releaseTurns(page.Data)
		for _, row := range page.Data {
			id := chatProviderString(accountObject(row), "id")
			if index, exists := positions[id]; exists && id != "" {
				turns[index] = row
				continue
			}
			positions[id] = len(turns)
			turns = append(turns, row)
		}
		if page.NextCursor == "" {
			return turns, nil
		}
		cursor = page.NextCursor
		cursors[cursor] = true
	}
}

func smallerCodexPage(limit int) int {
	if limit > 3 {
		return 3
	}
	return 1
}

// largeTurn reads the one turn after cursor, which does not fit in a message.
func (r *codexHistoryReader) largeTurn(ctx context.Context, cursor string) (codexHistoryPage, error) {
	page, err := r.turnPage(ctx, r.request, "notLoaded", cursor, 1)
	if err != nil || len(page.Data) != 1 {
		return page, err
	}
	turn := accountObject(page.Data[0])
	if id := chatProviderString(turn, "id"); id != "" {
		items, err := r.items(ctx, id)
		if err == nil {
			turn["items"] = items
			return page, nil
		}
		var refused *codex.RPCError
		if !errors.As(err, &refused) {
			return page, err
		}
	}
	// Codex has no item pages for a thread recorded before paginated history.
	if send, err := r.wide(ctx); err == nil {
		full, err := r.turnPage(ctx, send, "full", cursor, 1)
		if err == nil {
			return full, nil
		}
		if !errors.Is(err, codex.ErrResponseTooLarge) {
			return full, err
		}
	} else if ctx.Err() != nil {
		return page, ctx.Err()
	}
	// The summary still has the prompt and the final answer.
	page, err = r.turnPage(ctx, r.request, "summary", cursor, 1)
	if err != nil || len(page.Data) != 1 {
		return page, err
	}
	turn = accountObject(page.Data[0])
	items := historyRows(turn["items"])
	at := min(1, len(items))
	turn["items"] = append(append(append([]any{}, items[:at]...), codexHistoryGapItem()), items[at:]...)
	return page, nil
}

func codexHistoryGapItem() map[string]any {
	return map[string]any{"type": codexHistoryGap, "id": codexHistoryGap}
}

// items reads a turn from its start. An item that exceeds the limit by itself
// hides the cursor after it, so the rest is read from the turn's end.
func (r *codexHistoryReader) items(ctx context.Context, turn string) ([]any, error) {
	items, complete, err := r.itemsUntilOversized(ctx, turn, "asc")
	if err != nil || complete {
		return items, err
	}
	tail, _, err := r.itemsUntilOversized(ctx, turn, "desc")
	if err != nil {
		return nil, err
	}
	items = append(items, codexHistoryGapItem())
	for i := len(tail) - 1; i >= 0; i-- {
		items = append(items, tail[i])
	}
	return items, nil
}

func (r *codexHistoryReader) itemsUntilOversized(ctx context.Context, turn, direction string) (items []any, complete bool, err error) {
	items = []any{}
	cursors := map[string]bool{}
	cursor, limit := "", 10
	for {
		var page struct {
			Data       []struct{ Item map[string]any }
			NextCursor string
		}
		request := map[string]any{"threadId": r.id, "turnId": turn, "sortDirection": direction, "limit": limit}
		if cursor != "" {
			request["cursor"] = cursor
		}
		err := r.request(ctx, "thread/items/list", request, &page)
		if errors.Is(err, codex.ErrResponseTooLarge) {
			if limit == 1 {
				return items, false, nil
			}
			limit = smallerCodexPage(limit)
			continue
		}
		if err != nil {
			return nil, false, err
		}
		if page.Data == nil || cursors[page.NextCursor] || len(items)+len(page.Data) > maxHistoryItems {
			return nil, false, errors.New("Invalid or oversized Codex history pagination.")
		}
		for _, entry := range page.Data {
			r.release(entry.Item)
			items = append(items, entry.Item)
		}
		if page.NextCursor == "" {
			return items, true, nil
		}
		cursor = page.NextCursor
		cursors[cursor] = true
	}
}

func (r *codexHistoryReader) releaseTurns(turns []any) {
	for _, turn := range turns {
		for _, item := range historyRows(accountObject(turn)["items"]) {
			r.release(accountObject(item))
		}
	}
}

// releaseCodexImage drops inline image data that Codex also saved for this
// session. restoreCodexImage reads it back when the Chat takes its own copy.
func releaseCodexImage(home, session string, item map[string]any) {
	if chatProviderString(item, "type") != "imageGeneration" {
		return
	}
	if raw := chatProviderString(item, "result"); raw != "" && raw == codexGeneratedImage(home, session, chatProviderString(item, "savedPath")) {
		delete(item, "result")
	}
}
