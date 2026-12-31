package mcpserver

import (
	"context"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func (s *Service) subscribable(uri string) bool {
	return uri == statusURI(s.runID) || uri == costURI(s.runID)
}

// The notifier starts on the first subscribe: without one there is no background work.
func (s *Service) subscribeHandler(_ context.Context, req *sdkmcp.SubscribeRequest) error {
	if !s.subscribable(req.Params.URI) {
		return sdkmcp.ResourceNotFoundError(req.Params.URI)
	}
	return s.ensureNotifier()
}

func (s *Service) unsubscribeHandler(context.Context, *sdkmcp.UnsubscribeRequest) error { return nil }
