# MCP: the stdio bridge

> Baseline: afm `462bd5d4` · afm-engine `v1.2.1` (`11bddf2c`). Status: draft baseline; updated for afm engine `v1.3.0`.

## Scope
- `afm mcp serve --connect` (`afm:cmd/afm/mcp.go`): forwarding, session keep-alive, request IDs.
- Split from [mcp-serve](../mcp-serve/spec.md); part of the `MCP` family, IDs keep their numbers.

## Terms
- **bridge ID**: an ID with the prefix `afm-bridge-` (`mcpBridgeIDPrefix`).

## Requirements

### MCP-R14 The stdio bridge forwards without owning the run
`afm mcp serve --connect URL` accepts only loopback `http` URLs without userinfo (bare host:port → `/mcp`) and
`--transport stdio`; it refuses redirects. Stdout carries only protocol messages. It forwards tools, protocol
version and resource updates; stdin EOF deletes the session and exits 0 (also with a parked call); cancelled calls
are never sent later. A lost session or a run with `--mcp-off` exits 1 with a clear message and empty stdout. A failure that hits several
forwards at once still ends the bridge (it keeps one failure report and drops the rest).

Evidence: `afm:cmd/afm/mcp_test.go` `TestParseMCPConnect`, `TestMCPServeRefusesRedirects`, `TestMCPServeKeepsStdoutProtocolOnly`,
`TestMCPServeForwardsToolsAndProtocolVersion`, `TestMCPServeDeliversResourceUpdates`, `TestMCPServeStdinEOFDeletesSession`,
`TestMCPServeStdinEOFWithParkedCallDeletesSession`, `TestMCPServeCancelledCallIsNotSentLater`, `TestMCPServeSessionGoneFailsClearly`,
`TestMCPServeMCPDisabledFailsClearly`, `TestMCPServeReturnsAfterManyFailedForwards`

#### MCP-S04 bridge to a run without MCP
- GIVEN a run started with `--mcp-off`
- WHEN `afm mcp serve --connect http://127.0.0.1:P` starts
- THEN it exits 1 naming `--mcp-off` and writes nothing to stdout

### MCP-R41 The bridge keeps its session alive with a ping
After a successful `notifications/initialized` the bridge sends a JSON-RPC `ping` every 5 minutes
(`mcpKeepAliveEvery`) through the same connection, at most one in flight and none without a session id; the endpoint
closes a session no POST reached for 30 minutes and the notification stream does not count. The ping is registered
in the call registry and its answer is never written to stdout; a failed send that breaks the connection ends the
bridge. Sessions of direct HTTP clients with no calls still expire.

Evidence: `afm:cmd/afm/mcp_test.go` `TestMCPServeKeepsAQuietSessionAlive`; `afm:cmd/afm/mcp.go` `keepAlive`

### MCP-R42 Bridge and client request IDs never collide on the server
The bridge's own pings use IDs `afm-bridge-keepalive-<n>`. A client ID that starts with `afm-bridge-` reaches the
server with the prefix doubled (`endpointID`); the answer, a local refusal and a cancel (`requestId`) translate it
back (`clientID`), and the answer to a ping is never handed to the client. So a client call may take the ID of a
pending ping and is not refused as a duplicate; IDs outside the prefix pass unchanged.

Evidence: `afm:cmd/afm/mcp_test.go` `TestMCPBridgeClientCallMayTakeThePingID`,
`TestMCPBridgeRefusesABridgeLikeIDUnderTheClientID`, `TestMCPBridgeDuplicateIDIsRefusedLocally`

#### MCP-S41 client call with the ping's ID
- GIVEN a ping `afm-bridge-keepalive-1` waiting for its answer
- WHEN the client sends a call with ID `afm-bridge-keepalive-1`
- THEN the server sees a different ID, the client gets only its own answer under its own ID, and cancelling it does not touch the ping

### MCP-R43 The host pings its own sessions with the same interval
`mcpserver.KeepAliveEvery` (`sessionIdleTimeout / 6`, 5 min) is the one interval of the bridge, of the host gateway's sessions to
its clients and of the host's sessions to runs. The SDK idle timer counts POSTs only, so a client with a notification stream that
answers the ping keeps its session past 30 min; a client without a stream gets no ping and still expires, because the gateway does
not close a session on a failed ping (`KeepAliveFailureThreshold: math.MaxInt`). A run that does not answer within 2.5 min loses
the host's session and subscribers get one "may have changed". `Gateway.Close` cuts every outgoing ping short.

Evidence: `afm:pkg/serve/subscriptions_test.go` `TestListeningSubscriberOutlivesTheIdleTimeouts`,
`TestClientWithoutANotificationStreamKeepsItsSession`; `TestCloseDoesNotWaitForAnUnansweredPing`, `TestCloseEndsAnUnansweredPingToARun`; `afm:pkg/mcpserver/service.go` `KeepAliveEvery`

## Errors and rejections
| ID | Condition | Observable result | Evidence |
|----|-----------|-------------------|----------|
| MCP-E08 | non-loopback `--connect` or redirect | bridge refuses | `TestParseMCPConnect`, `TestMCPServeRefusesRedirects` |

## Coverage gaps and discrepancies
- **MCP-G06** (untested): the 5-minute ping interval is a package variable; the live check covers only that ID spaces
  do not clash, not a real 30-minute idle.
