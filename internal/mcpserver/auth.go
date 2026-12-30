package mcpserver

import (
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/flexdinesh/arto/internal/agentops"
)

var errUnauthenticated = errors.New("unauthenticated: connect with OAuth")

// caller translates verified bearer metadata into the trusted operation
// caller: the token's user acting in its connection's team (Extra["team"]).
// Without a token, a user or a team, the caller is unauthenticated.
func caller(extra *mcp.RequestExtra) (agentops.Caller, error) {
	if extra == nil || extra.TokenInfo == nil || extra.TokenInfo.UserID == "" {
		return agentops.Caller{}, errUnauthenticated
	}
	team, _ := extra.TokenInfo.Extra["team"].(string)
	if team == "" {
		return agentops.Caller{}, errUnauthenticated
	}
	via, _ := extra.TokenInfo.Extra["via"].(string)
	return agentops.Caller{UserID: extra.TokenInfo.UserID, TeamID: team, Via: via}, nil
}
