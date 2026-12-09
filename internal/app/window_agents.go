// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"sync"
	"sync/atomic"
)

// windowIPC is the local channel of the window's Myna, for Settings > Agents.
var windowIPC atomic.Pointer[ipcServer]

// revoked holds the processes the owner cut off in this run; a new run of the agent connects again.
var revoked sync.Map

// Agents is Settings > Agents: the connections, what they did, and the lines that connect a new one.
type Agents struct {
	MayApprove bool        `json:"mayApprove"`
	Agents     []AgentInfo `json:"agents"`
	Activity   []Activity  `json:"activity"`
	Command    string      `json:"command"`
	CLI        string      `json:"cli"`
	OnPath     CommandLine `json:"onPath"`
}

func cutOff(pid int) bool {
	_, ok := revoked.Load(pid)
	return ok
}

func (s *PostService) Agents() (Agents, error) {
	out := Agents{Agents: []AgentInfo{}, Activity: []Activity{}}
	if e, err := hostCmdEnv(); err == nil {
		out.CLI, out.OnPath = e.cli(), commandLine(e)
		_, out.Command = mcpCommand(e.argv())
	}
	srv := windowIPC.Load()
	if srv == nil {
		may, err := s.agentsMayApprove()
		out.MayApprove = may
		return out, err
	}
	v, err := srv.agents(nil)
	out.MayApprove, out.Agents, out.Activity = v.MayApprove, v.Agents, v.Activity
	return out, err
}

// Revoke closes the connection of the agent process pid and refuses it until Myna restarts.
func (s *PostService) Revoke(pid int) error {
	srv := windowIPC.Load()
	if srv == nil {
		return codeErr("not_found", "no agent is connected")
	}
	revoked.Store(pid, true)
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for c := range srv.conns {
		c.mu.Lock()
		match := c.info.PID == pid
		c.mu.Unlock()
		if match {
			c.Close()
		}
	}
	return nil
}
