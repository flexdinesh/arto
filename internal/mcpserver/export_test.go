package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/flexdinesh/arto/internal/agentops"
	"github.com/flexdinesh/arto/internal/store"
)

// NewServerAs is NewServer acting for ownerID in the installation team
// without a token, so in-memory clients can call user-scoped tools.
func NewServerAs(opts Options, ownerID string) *mcp.Server {
	return NewServerAsIn(opts, ownerID, store.DefaultTeamID)
}

// NewServerAsIn is NewServerAs acting in teamID.
func NewServerAsIn(opts Options, ownerID, teamID string) *mcp.Server {
	return hostedServer(opts, func(context.Context, *mcp.RequestExtra) (agentops.Caller, error) {
		return agentops.Caller{UserID: ownerID, TeamID: teamID, Via: "test"}, nil
	})
}

// Caller is the hosted caller resolution from verified token metadata.
func Caller(extra *mcp.RequestExtra) (agentops.Caller, error) { return caller(extra) }
