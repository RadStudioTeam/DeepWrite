package testutil

import (
	"testing"

	"deepwrite/api/internal/domain"
	"deepwrite/api/internal/repo"
)

func testConversations(t *testing.T, newStore func(*testing.T) repo.Store) {
	st := newStore(t)
	w := bootstrap(t, st, "conv", at(0))
	other := bootstrap(t, st, "conv-other", at(0))
	team := teamSpace(t, st, w.user, "Conv Team", at(0))

	newConv := func(spaceID, userID, title string, created, updated int) *domain.Conversation {
		return &domain.Conversation{ID: uid(), SpaceID: spaceID, UserID: userID, Title: title, CreatedAt: at(created), UpdatedAt: at(updated)}
	}

	// --- create + get -------------------------------------------------------
	c1 := newConv(w.space.ID, w.user.ID, "First chat", 0, 0)
	must(t, st.CreateConversation(ctx(), c1))
	got, err := st.GetConversation(ctx(), w.space.ID, c1.ID)
	must(t, err)
	if got.Title != "First chat" || got.UserID != w.user.ID || got.SpaceID != w.space.ID || got.MessageCount != 0 ||
		!got.CreatedAt.Equal(at(0)) || !got.UpdatedAt.Equal(at(0)) {
		t.Fatalf("GetConversation mismatch: %+v", got)
	}
	_, err = st.GetConversation(ctx(), other.space.ID, c1.ID)
	mustErr(t, err, domain.ErrNotFound)
	_, err = st.GetConversation(ctx(), w.space.ID, uid())
	mustErr(t, err, domain.ErrNotFound)

	dupConv := *c1
	dupConv.Title = "Dup"
	mustErr(t, st.CreateConversation(ctx(), &dupConv), domain.ErrConflict)
	mustErr(t, st.CreateConversation(ctx(), newConv(uid(), w.user.ID, "Ghost", 1, 1)), domain.ErrNotFound)
	mustErr(t, st.CreateConversation(ctx(), newConv(w.space.ID, uid(), "Ghost", 1, 1)), domain.ErrNotFound)

	c2 := newConv(w.space.ID, w.user.ID, "Second chat", 1, 15)
	c3 := newConv(w.space.ID, other.user.ID, "Other user's chat", 2, 100)
	c4 := newConv(other.space.ID, w.user.ID, "Other space chat", 3, 110)
	c5 := newConv(team.ID, w.user.ID, "Team chat", 4, 5)
	for _, c := range []*domain.Conversation{c2, c3, c4, c5} {
		must(t, st.CreateConversation(ctx(), c))
	}

	// --- messages: ordering, citations, conversation touch ------------------
	userMsg := &domain.Message{ID: uid(), ConversationID: c1.ID, Role: domain.RoleUser, Content: "Hello there", CreatedAt: at(10)}
	must(t, st.CreateMessage(ctx(), userMsg))
	if userMsg.Citations == nil {
		t.Fatal("CreateMessage did not normalise nil citations to an empty slice")
	}
	runID := "run-" + uid()
	assistantMsg := &domain.Message{
		ID: uid(), ConversationID: c1.ID, Role: domain.RoleAssistant, Content: "Hi, here is the answer", RunID: runID,
		Citations: []domain.Citation{{
			Index: 1, SourceID: "src-1", SourceTitle: "Source One", ChunkID: "chunk-1",
			URL: "https://example.test/1", Excerpt: "excerpt text",
		}},
		CreatedAt: at(20),
	}
	must(t, st.CreateMessage(ctx(), assistantMsg))

	gotConv, err := st.GetConversation(ctx(), w.space.ID, c1.ID)
	must(t, err)
	if gotConv.MessageCount != 2 || !gotConv.UpdatedAt.Equal(at(20)) {
		t.Fatalf("conversation after messages: count=%d updated=%v (want 2, %v)", gotConv.MessageCount, gotConv.UpdatedAt, at(20))
	}
	msgs, err := st.ListMessages(ctx(), c1.ID)
	must(t, err)
	if len(msgs) != 2 {
		t.Fatalf("ListMessages len = %d, want 2", len(msgs))
	}
	u, a := msgs[0], msgs[1]
	if u.ID != userMsg.ID || u.ConversationID != c1.ID || u.Role != domain.RoleUser || u.Content != "Hello there" ||
		u.RunID != "" || !u.CreatedAt.Equal(at(10)) {
		t.Fatalf("user message mismatch: %+v", u)
	}
	if u.Citations == nil || len(u.Citations) != 0 {
		t.Fatalf("user message citations = %#v, want empty non-nil", u.Citations)
	}
	if a.ID != assistantMsg.ID || a.Role != domain.RoleAssistant || a.Content != "Hi, here is the answer" ||
		a.RunID != runID || !a.CreatedAt.Equal(at(20)) || len(a.Citations) != 1 {
		t.Fatalf("assistant message mismatch: %+v", a)
	}
	ac := a.Citations[0]
	if ac.Index != 1 || ac.SourceID != "src-1" || ac.SourceTitle != "Source One" || ac.ChunkID != "chunk-1" ||
		ac.URL != "https://example.test/1" || ac.Excerpt != "excerpt text" {
		t.Fatalf("citation round trip mismatch: %+v", ac)
	}

	// Returned messages are defensive copies: mutating them does not change the
	// store (matters for the in-memory implementation).
	msgs[1].Citations[0].SourceTitle = "MUTATED"
	msgs[1].Content = "MUTATED"
	msgsAgain, err := st.ListMessages(ctx(), c1.ID)
	must(t, err)
	if msgsAgain[1].Citations[0].SourceTitle != "Source One" || msgsAgain[1].Content != "Hi, here is the answer" {
		t.Fatalf("ListMessages returned aliased data: %+v", msgsAgain[1])
	}

	// Missing parent conversation is lenient for ListMessages; unknown ids get
	// an empty (non-nil) slice.
	emptyMsgs, err := st.ListMessages(ctx(), uid())
	must(t, err)
	if emptyMsgs == nil || len(emptyMsgs) != 0 {
		t.Fatalf("ListMessages(unknown) = %#v, want empty non-nil", emptyMsgs)
	}

	// Message errors: duplicate id (same or another conversation), missing
	// conversation, invalid role.
	dupMsg := *userMsg
	dupMsg.CreatedAt = at(21)
	mustErr(t, st.CreateMessage(ctx(), &dupMsg), domain.ErrConflict)
	crossDup := &domain.Message{ID: userMsg.ID, ConversationID: c3.ID, Role: domain.RoleUser, Content: "dup across convs", CreatedAt: at(21)}
	mustErr(t, st.CreateMessage(ctx(), crossDup), domain.ErrConflict)
	mustErr(t, st.CreateMessage(ctx(), &domain.Message{ID: uid(), ConversationID: uid(), Role: domain.RoleUser, Content: "orphan", CreatedAt: at(21)}), domain.ErrNotFound)
	mustErr(t, st.CreateMessage(ctx(), &domain.Message{ID: uid(), ConversationID: c1.ID, Role: "system", Content: "bad role", CreatedAt: at(21)}), domain.ErrConflict)

	// --- list conversations: user/space scoping, ordering, counts, paging ----
	list, total, err := st.ListConversations(ctx(), w.space.ID, w.user.ID, 10, 0)
	must(t, err)
	if total != 2 || len(list) != 2 {
		t.Fatalf("ListConversations(c1,c2) = total %d, %d items", total, len(list))
	}
	if list[0].ID != c1.ID || list[1].ID != c2.ID {
		t.Fatalf("conversation order: got %s,%s want c1,c2", list[0].ID, list[1].ID)
	}
	if list[0].MessageCount != 2 || list[1].MessageCount != 0 {
		t.Fatalf("conversation message counts: %d,%d", list[0].MessageCount, list[1].MessageCount)
	}
	otherUserList, total, err := st.ListConversations(ctx(), w.space.ID, other.user.ID, 10, 0)
	must(t, err)
	if total != 1 || len(otherUserList) != 1 || otherUserList[0].ID != c3.ID || otherUserList[0].Title != "Other user's chat" {
		t.Fatalf("other user's conversations: total=%d %+v", total, otherUserList)
	}
	// c4 (other space) and c5 (team space) are not in w.space.
	listTeam, total, err := st.ListConversations(ctx(), team.ID, w.user.ID, 10, 0)
	must(t, err)
	if total != 1 || len(listTeam) != 1 || listTeam[0].ID != c5.ID {
		t.Fatalf("team conversations: total=%d %+v", total, listTeam)
	}
	// Pagination.
	l1, total, err := st.ListConversations(ctx(), w.space.ID, w.user.ID, 1, 0)
	must(t, err)
	if total != 2 || len(l1) != 1 || l1[0].ID != c1.ID {
		t.Fatalf("conversation page 1: total=%d %+v", total, l1)
	}
	l2, total, err := st.ListConversations(ctx(), w.space.ID, w.user.ID, 1, 1)
	must(t, err)
	if total != 2 || len(l2) != 1 || l2[0].ID != c2.ID {
		t.Fatalf("conversation page 2: total=%d %+v", total, l2)
	}
	lEnd, total, err := st.ListConversations(ctx(), w.space.ID, w.user.ID, 5, 10)
	must(t, err)
	if total != 2 || len(lEnd) != 0 || lEnd == nil {
		t.Fatalf("conversation page beyond end: total=%d %#v", total, lEnd)
	}
	lAll, total, err := st.ListConversations(ctx(), w.space.ID, w.user.ID, 0, 0)
	must(t, err)
	if total != 2 || len(lAll) != 2 {
		t.Fatalf("conversation limit<=0 should mean no limit: total=%d len=%d", total, len(lAll))
	}
	// Unknown user -> empty non-nil.
	lNone, total, err := st.ListConversations(ctx(), w.space.ID, uid(), 10, 0)
	must(t, err)
	if total != 0 || len(lNone) != 0 || lNone == nil {
		t.Fatalf("unknown user's conversations: total=%d %#v", total, lNone)
	}

	// --- update conversation -------------------------------------------------
	upd := *gotConv
	upd.Title = "Renamed chat"
	upd.UpdatedAt = at(30)
	upd.UserID = uid()
	upd.CreatedAt = at(999)
	must(t, st.UpdateConversation(ctx(), &upd))
	gotUpd, err := st.GetConversation(ctx(), w.space.ID, c1.ID)
	must(t, err)
	if gotUpd.Title != "Renamed chat" || !gotUpd.UpdatedAt.Equal(at(30)) || gotUpd.UserID != w.user.ID ||
		!gotUpd.CreatedAt.Equal(at(0)) || gotUpd.MessageCount != 2 {
		t.Fatalf("UpdateConversation result: %+v", gotUpd)
	}
	wrongConv := *gotUpd
	wrongConv.SpaceID = other.space.ID
	wrongConv.Title = "hijack"
	mustErr(t, st.UpdateConversation(ctx(), &wrongConv), domain.ErrNotFound)
	mustErr(t, st.UpdateConversation(ctx(), &domain.Conversation{ID: uid(), SpaceID: w.space.ID, Title: "missing"}), domain.ErrNotFound)

	// A new message bumps the conversation to the top by updated_at.
	bump := &domain.Message{ID: uid(), ConversationID: c2.ID, Role: domain.RoleUser, Content: "bump", CreatedAt: at(40)}
	must(t, st.CreateMessage(ctx(), bump))
	list, total, err = st.ListConversations(ctx(), w.space.ID, w.user.ID, 10, 0)
	must(t, err)
	if total != 2 || list[0].ID != c2.ID || list[1].ID != c1.ID || list[0].MessageCount != 1 {
		t.Fatalf("conversation order after bump: total=%d %+v", total, list)
	}

	// --- delete: scoped, cascades messages, clears runs.conversation_id -----
	run := &domain.Run{ID: uid(), SpaceID: w.space.ID, UserID: w.user.ID, Kind: domain.RunKindChat, Status: domain.RunSucceeded, ConversationID: c2.ID, CreatedAt: at(40)}
	must(t, st.CreateRun(ctx(), run))
	mustErr(t, st.DeleteConversation(ctx(), other.space.ID, c2.ID), domain.ErrNotFound)
	_, err = st.GetConversation(ctx(), w.space.ID, c2.ID)
	must(t, err) // still exists after the failed scoped delete
	must(t, st.DeleteConversation(ctx(), w.space.ID, c2.ID))
	_, err = st.GetConversation(ctx(), w.space.ID, c2.ID)
	mustErr(t, err, domain.ErrNotFound)
	goneMsgs, err := st.ListMessages(ctx(), c2.ID)
	must(t, err)
	if goneMsgs == nil || len(goneMsgs) != 0 {
		t.Fatalf("messages survived conversation delete: %#v", goneMsgs)
	}
	gotRun, err := st.GetRun(ctx(), w.space.ID, run.ID)
	must(t, err)
	if gotRun.ConversationID != "" {
		t.Fatalf("run.conversation_id = %q after conversation delete, want empty", gotRun.ConversationID)
	}
	list, total, err = st.ListConversations(ctx(), w.space.ID, w.user.ID, 10, 0)
	must(t, err)
	if total != 1 || len(list) != 1 || list[0].ID != c1.ID {
		t.Fatalf("conversations after delete: total=%d %+v", total, list)
	}
	mustErr(t, st.DeleteConversation(ctx(), w.space.ID, c2.ID), domain.ErrNotFound)
	mustErr(t, st.DeleteConversation(ctx(), w.space.ID, uid()), domain.ErrNotFound)
}
