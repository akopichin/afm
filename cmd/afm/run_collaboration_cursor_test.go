package main

import (
	"math"
	"testing"

	"github.com/akopichin/afm-engine/engine"
	"github.com/akopichin/afm/contracts/assistants"
)

// discussionOnly serves the two discussion reads collaborationDiscussion.Messages makes.
type discussionOnly struct {
	engine.CollaborationAPI
	messages []assistants.DiscussionMessage
}

func (d discussionOnly) stageDiscussion(string) ([]assistants.DiscussionMessage, error) {
	return d.messages, nil
}

func (d discussionOnly) UnansweredDiscussionPosts(string) map[string]bool { return nil }

func TestDiscussionMessages_CursorPastTheEndIsAnEmptyLastPage(t *testing.T) {
	api := discussionOnly{messages: []assistants.DiscussionMessage{{ID: "m1"}, {ID: "m2"}}}
	for _, cursor := range []uint64{3, 1 << 63, math.MaxUint64} {
		page, next, hasMore, err := collaborationDiscussion{api, api.stageDiscussion}.Messages("s1", cursor, 10)
		if err != nil || len(page) != 0 || next != 2 || hasMore {
			t.Fatalf("cursor %d: page=%v next=%d hasMore=%v err=%v", cursor, page, next, hasMore, err)
		}
	}
	page, next, hasMore, err := collaborationDiscussion{api, api.stageDiscussion}.Messages("s1", 1, 10)
	if err != nil || len(page) != 1 || page[0].ID != "m2" || next != 2 || hasMore {
		t.Fatalf("cursor 1: page=%v next=%d hasMore=%v err=%v", page, next, hasMore, err)
	}
}
