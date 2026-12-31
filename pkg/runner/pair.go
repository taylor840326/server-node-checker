package runner

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/taylor840326/server-node-checker/pkg/criteria"
	"github.com/taylor840326/server-node-checker/pkg/node"
	"github.com/taylor840326/server-node-checker/pkg/plugin"
	"github.com/taylor840326/server-node-checker/pkg/scenario"
	"github.com/taylor840326/server-node-checker/pkg/state"
)

// pairNodes returns the node view handed to a pairwise plugin. The control
// node is included; its NIC addresses come from nodes.yaml nodes[].nics.
func (r *run) pairNodes() []plugin.PairNode {
	out := make([]plugin.PairNode, 0, len(r.opts.Nodes))
	for _, n := range r.opts.Nodes {
		out = append(out, plugin.PairNode{
			Name: n.Name, Address: n.Address, IsControl: n.Role == node.RoleControl,
			Nics: n.Nics,
		})
	}
	return out
}

func (r *run) pairEnv(rt *nodeRuntime, c scenario.CheckSpec, opts map[string]any, dur time.Duration) *plugin.Env {
	return &plugin.Env{
		Node: rt.node, Exec: rt.exec, Profile: plugin.Profile(r.opts.Profile), Duration: dur,
		Options: opts,
		Report: func(metric string, value float64) {
			r.reportLive(c.Name, rt.node.Name, metric, value)
		},
		Logf: func(format string, args ...any) {
			r.log("INFO", "["+rt.node.Name+"] "+format, args...)
		},
		BinaryPath: r.opts.BinaryPath, RunID: r.opts.RunID,
		IsControl:    rt.node.Role == node.RoleControl,
		PluginBinary: rt.pluginBins[c.Plugin],
	}
}

type ethtoolProbe struct {
	mbps float64
	note string
}

// probePairSpeeds resolves the initiator baseline for every source node/NIC
// used by the plan: an explicit baselineMbps option wins, otherwise it runs
// `ethtool <nic>` and parses the negotiated Speed. An unparseable/failed
// probe is recorded as note and makes any direction initiated by that
// node/NIC SKIP.
func (r *run) probePairSpeeds(ctx context.Context, plan plugin.PairPlan, opts map[string]any) map[string]map[string]ethtoolProbe {
	out := map[string]map[string]ethtoolProbe{}
	needed := map[string]map[string]bool{}
	for _, t := range plan.Tests {
		if needed[t.Source()] == nil {
			needed[t.Source()] = map[string]bool{}
		}
		needed[t.Source()][t.NIC] = true
	}
	for _, rt := range r.rts {
		out[rt.node.Name] = map[string]ethtoolProbe{}
		var nics []string
		for nic := range needed[rt.node.Name] {
			nics = append(nics, nic)
		}
		sort.Strings(nics)
		for _, nic := range nics {
			p := ethtoolProbe{}
			if rt.err != nil || rt.exec == nil {
				p.note = fmt.Sprintf("ethtool: node %s unavailable", rt.node.Name)
				out[rt.node.Name][nic] = p
				continue
			}
			if override, ok, oerr := plugin.BaselineOverride(opts, nic); oerr != nil {
				p.note = fmt.Sprintf("baselineMbps: %v", oerr)
				out[rt.node.Name][nic] = p
				continue
			} else if ok {
				p.mbps = override
				r.log("OK", "iperf2 baselineMbps override %s on %s = %.0f Mb/s", nic, rt.node.Name, override)
				out[rt.node.Name][nic] = p
				continue
			}
			pctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			mbps, note := plugin.ProbeEthtoolSpeed(pctx, rt.exec, rt.node.Name, nic, 10*time.Second)
			cancel()
			p.mbps, p.note = mbps, note
			if p.note == "" {
				r.log("OK", "iperf2 ethtool %s on %s = %.0f Mb/s", nic, rt.node.Name, mbps)
			} else {
				r.log("WARN", "iperf2 %s", p.note)
			}
			out[rt.node.Name][nic] = p
		}
	}
	return out
}

func (r *run) runPairCheck(ctx context.Context, idx int, c scenario.CheckSpec, p plugin.Plugin, px plugin.PairwiseExecutor, plan plugin.PairPlan, dur time.Duration, opts map[string]any, cc criteria.Criteria, start time.Time) plugin.Verdict {
	total := len(plan.Tests)
	if total == 0 || len(plan.NICs) == 0 {
		err := fmt.Errorf("iperf2: empty pairwise plan")
		r.emit("ERROR %s · %s", c.Name, err.Error())
		r.log("ERROR", "%s · %s", c.Name, err.Error())
		r.markCheckError(idx, start, err)
		return plugin.Error
	}
	totalTestDur := time.Duration(total) * dur
	// Auto-extend the check budget: all directed tests plus a fixed
	// startup/cleanup buffer per NIC (confirmed requirement Q3).
	totalTimeout := totalTestDur + time.Duration(len(plan.NICs))*3*time.Minute
	ctx, cancelTimeout := context.WithTimeout(ctx, totalTimeout)
	defer cancelTimeout()
	perNIC := total / len(plan.NICs)
	if perNIC < 1 {
		perNIC = 1
	}
	pairs := make([]state.PairInfo, total)
	for i, t := range plan.Tests {
		pairs[i] = state.PairInfo{
			Index: t.Index, NIC: t.NIC, ClientNIC: t.ClientNIC, ServerNIC: t.ServerNIC,
			From: t.Source(), To: t.Target(),
			Reverse: t.Reverse, Client: t.Client, Server: t.Server,
			State: "pending", Command: t.Command,
		}
	}

	r.emit("RUN %s · %s · %d directions · duration=%s/dir · NICs=%s", c.Name, checkDisplayName(c.Name), total, scenario.FormatDuration(dur), strings.Join(plan.NICs, ","))
	r.log("RUN", "%s started · %d nodes × %d NICs · %d directed tests × %s · threshold %.0f%%",
		c.Name, len(r.rts), len(plan.NICs), total, scenario.FormatDuration(dur), plan.ThresholdPercent)
	r.st.Update(func(s *state.Snapshot) {
		ci := &s.Checks[idx]
		ci.State = state.CheckRunning
		ci.StartedAt = start.Format(time.RFC3339)
		ci.DurationSeconds = totalTestDur.Seconds()
		ci.Progress = 0
		ci.Verdict = ""
		ci.ThresholdPercent = plan.ThresholdPercent
		ci.NICs = append([]string(nil), plan.NICs...)
		ci.Pairs = append([]state.PairInfo(nil), pairs...)
		ci.Message = "starting iperf2 servers"
		s.Status.Message = checkDisplayName(c.Name) + " in progress"
		for i := range s.Nodes {
			n := &s.Nodes[i]
			n.CurrentCheck = c.Name
			n.CheckState = state.CheckRunning
			n.Progress = 0
			n.Verdict = ""
			n.Message = "starting iperf2 servers"
		}
	})

	// Start server mode on every node concurrently, then wait for readiness.
	servers := map[string]plugin.PairServerHandle{}
	var smu sync.Mutex
	var startErr error
	var swg sync.WaitGroup
	startCtx, cancelStart := context.WithTimeout(ctx, 45*time.Second)
	for _, rt := range r.rts {
		swg.Add(1)
		go func(rt *nodeRuntime) {
			defer swg.Done()
			fail := func(err error) {
				smu.Lock()
				if startErr == nil {
					startErr = err
				}
				smu.Unlock()
			}
			if rt.err != nil || rt.exec == nil {
				fail(fmt.Errorf("node %s unavailable: %s", rt.node.Name, rt.errText()))
				return
			}
			if rt.pluginBins[c.Plugin] == "" {
				fail(fmt.Errorf("plugin %q binary is not available on node %s", c.Plugin, rt.node.Name))
				return
			}
			env := r.pairEnv(rt, c, opts, dur)
			h, err := px.StartPairServer(startCtx, env)
			if err != nil {
				fail(err)
				return
			}
			readyCtx, cancel := context.WithTimeout(startCtx, 30*time.Second)
			err = h.WaitReady(readyCtx)
			cancel()
			if err != nil {
				_ = h.Stop()
				fail(err)
				return
			}
			smu.Lock()
			servers[rt.node.Name] = h
			smu.Unlock()
		}(rt)
	}
	swg.Wait()
	cancelStart()
	stopServers := func() {
		smu.Lock()
		defer smu.Unlock()
		for name, h := range servers {
			if err := h.Stop(); err != nil {
				r.log("WARN", "iperf2 server stop on %s: %v", name, err)
			}
		}
	}
	if startErr != nil {
		stopServers()
		r.log("ERROR", "iperf2 server start failed: %v", startErr)
		r.emit("ERROR %s · %s", c.Name, startErr.Error())
		r.markCheckError(idx, start, fmt.Errorf("iperf2 server start failed: %w", startErr))
		return plugin.Error
	}
	r.log("OK", "iperf2 servers started on %d nodes · port %d", len(servers), plan.Port)
	defer func() {
		stopServers()
		r.log("INFO", "iperf2 servers stopped on %d nodes", len(servers))
	}()

	// Probe the initiator's negotiated NIC speed once per node/NIC. The
	// baseline belongs to the source node of each direction.
	speeds := r.probePairSpeeds(ctx, plan, opts)

	var pstate struct {
		mu       sync.Mutex
		done     int
		cur      int
		curStart time.Time
		curTest  plugin.PairTest
		started  bool
	}
	pstate.cur = -1
	stop := make(chan struct{})
	tickerDone := make(chan struct{})
	go func() {
		defer close(tickerDone)
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				pstate.mu.Lock()
				done := pstate.done
				cur := pstate.cur
				curStart := pstate.curStart
				curTest := pstate.curTest
				started := pstate.started
				pstate.mu.Unlock()
				el := time.Since(start)
				curEl := 0.0
				frac := 0.0
				if cur >= 0 && !curStart.IsZero() {
					curEl = time.Since(curStart).Seconds()
					if dur > 0 {
						frac = curEl / dur.Seconds()
						if frac > 1 {
							frac = 1
						}
					}
				}
				prog := (float64(done) + frac) / float64(total)
				if prog > 1 {
					prog = 1
				}
				remaining := float64(total-done)*dur.Seconds() - curEl
				if remaining < 0 {
					remaining = 0
				}
				msg := ""
				if started && cur >= 0 && cur < len(plan.Tests) {
					pairNum := ((curTest.Index-1)%perNIC)/2 + 1
					totalPairs := perNIC / 2
					if totalPairs < 1 {
						totalPairs = 1
					}
					msg = fmt.Sprintf("NIC %s · pair %d/%d · %s (%s → %s) · %d/%d directions done",
						pairTestNICLabel(curTest), pairNum, totalPairs, curTest.Direction(), curTest.Source(), curTest.Target(), done, total)
				}
				r.st.Update(func(s *state.Snapshot) {
					ci := &s.Checks[idx]
					if ci.State != state.CheckRunning {
						return
					}
					ci.ElapsedSeconds = el.Seconds()
					ci.Progress = prog
					ci.RemainingSeconds = remaining
					if msg != "" {
						ci.Message = msg
					}
					s.Status.ElapsedSeconds = time.Since(r.started).Seconds()
					eta := remaining
					s.Status.EtaSeconds = &eta
					for i := range s.Nodes {
						if s.Nodes[i].CurrentCheck == c.Name && s.Nodes[i].CheckState == state.CheckRunning {
							s.Nodes[i].Progress = prog
						}
					}
				})
			}
		}
	}()

	results := make([]plugin.PairResult, total)
	passCount, failCount, skipCount, errCount := 0, 0, 0, 0

	recordPair := func(i int, t plugin.PairTest, res plugin.PairResult) {
		results[i] = res
		r.st.Update(func(s *state.Snapshot) {
			ci := &s.Checks[idx]
			if i >= len(ci.Pairs) {
				return
			}
			p := &ci.Pairs[i]
			p.State = "done"
			p.ClientNIC = res.ClientNIC
			p.ServerNIC = res.ServerNIC
			p.SumMbps = res.SumMbps
			p.BaselineMbps = res.BaselineMbps
			p.UtilizationPercent = res.UtilizationPercent
			p.Verdict = string(res.Verdict)
			p.Note = res.Note
			ci.Progress = float64(i+1) / float64(total)
			ci.Message = pairProgressMessage(t, res, i+1, total, perNIC)
			for ni := range s.Nodes {
				if s.Nodes[ni].CurrentCheck == c.Name {
					s.Nodes[ni].Progress = ci.Progress
					s.Nodes[ni].Message = ci.Message
				}
			}
			s.Status.ElapsedSeconds = time.Since(r.started).Seconds()
		})
	}

	for i, t := range plan.Tests {
		if ctx.Err() != nil {
			for j := i; j < total; j++ {
				res := pairBaseResult(plan.Tests[j], plan.ThresholdPercent)
				res.Verdict = plugin.Error
				res.Note = "interrupted"
				recordPair(j, plan.Tests[j], res)
				errCount++
			}
			break
		}
		// Probe result for the initiator (source) node's NIC.
		probe := ethtoolProbe{}
		if byNIC, ok := speeds[t.Source()]; ok {
			probe = byNIC[t.NIC]
		}
		pair := t
		pair.BaselineMbps = probe.mbps
		pair.BaselineNote = probe.note

		r.st.Update(func(s *state.Snapshot) {
			ci := &s.Checks[idx]
			if i < len(ci.Pairs) {
				ci.Pairs[i].State = "running"
			}
			ci.Message = fmt.Sprintf("NIC %s · pair %d/%d · %s (%s → %s) · %d/%d directions done",
				pairTestNICLabel(t), ((t.Index-1)%perNIC)/2+1, max(1, perNIC/2), t.Direction(), t.Source(), t.Target(), i, total)
			for ni := range s.Nodes {
				if s.Nodes[ni].CurrentCheck == c.Name {
					s.Nodes[ni].Message = ci.Message
				}
			}
		})
		pstate.mu.Lock()
		pstate.done = i
		pstate.cur = i
		pstate.curStart = time.Now()
		pstate.curTest = t
		pstate.started = true
		pstate.mu.Unlock()

		var res plugin.PairResult
		if probe.note != "" || probe.mbps <= 0 {
			// No valid negotiated speed on the initiator: SKIP this direction
			// and record it for later retest; continue the remaining plan.
			res = pairBaseResult(t, plan.ThresholdPercent)
			res.Verdict = plugin.Skip
			res.Note = probe.note
			if res.Note == "" {
				res.Note = fmt.Sprintf("ethtool: no valid Speed on %s %s (retest required)", t.Source(), t.NIC)
			}
			if !strings.Contains(strings.ToLower(res.Note), "retest") {
				res.Note += " (retest required)"
			}
		} else {
			rt := r.rtByName(t.Client)
			if rt == nil || rt.exec == nil {
				res = pairBaseResult(t, plan.ThresholdPercent)
				res.Verdict = plugin.Error
				res.Note = fmt.Sprintf("client node %s unavailable", t.Client)
			} else if rt.pluginBins[c.Plugin] == "" {
				res = pairBaseResult(t, plan.ThresholdPercent)
				res.Verdict = plugin.Error
				res.Note = fmt.Sprintf("plugin %q binary is not available on node %s", c.Plugin, t.Client)
			} else {
				testCtx, cancel := context.WithTimeout(ctx, dur+time.Minute)
				data, err := px.RunPairClient(testCtx, r.pairEnv(rt, c, opts, dur), pair)
				cancel()
				if err != nil {
					res = pairBaseResult(t, plan.ThresholdPercent)
					res.Verdict = plugin.Error
					if ctx.Err() != nil {
						res.Note = "interrupted"
					} else if errors.Is(err, context.DeadlineExceeded) {
						res.Note = fmt.Sprintf("client test timed out after %s", dur+time.Minute)
					} else {
						res.Note = err.Error()
					}
				} else {
					res = pairResultFromData(t, data, plan.ThresholdPercent)
				}
			}
		}
		if res.ThresholdPercent == 0 {
			res.ThresholdPercent = plan.ThresholdPercent
		}
		if res.NIC == "" {
			res.NIC = t.NIC
		}
		if res.ClientNIC == "" {
			res.ClientNIC = t.ClientNIC
		}
		if res.ServerNIC == "" {
			res.ServerNIC = t.ServerNIC
		}
		if res.Client == "" {
			res.Client = t.Client
		}
		if res.Server == "" {
			res.Server = t.Server
		}
		if res.From == "" || res.To == "" {
			res.From, res.To = t.Source(), t.Target()
		}
		res.Reverse = t.Reverse
		switch res.Verdict {
		case plugin.Pass:
			passCount++
		case plugin.Fail:
			failCount++
		case plugin.Skip:
			skipCount++
		default:
			errCount++
		}
		recordPair(i, t, res)
		pstate.mu.Lock()
		pstate.done = i + 1
		pstate.cur = -1
		pstate.curStart = time.Time{}
		pstate.mu.Unlock()

		// Per-direction log lines.
		switch res.Verdict {
		case plugin.Pass:
			r.log("OK", "iperf2 %s · %s → %s · %s · %.2f Gbps (%.1f%% of %.0f Mbps) · PASS",
				pairTestNICLabel(t), t.Source(), t.Target(), t.Direction(), res.SumMbps/1000, res.UtilizationPercent, res.BaselineMbps)
		case plugin.Fail:
			r.log("FAIL", "iperf2 %s · %s → %s · %s · %.2f Gbps (%.1f%% of %.0f Mbps) · FAIL below %.0f%% target",
				pairTestNICLabel(t), t.Source(), t.Target(), t.Direction(), res.SumMbps/1000, res.UtilizationPercent, res.BaselineMbps, plan.ThresholdPercent)
		case plugin.Skip:
			r.log("SKIP", "iperf2 %s · %s → %s · %s · %s", pairTestNICLabel(t), t.Source(), t.Target(), t.Direction(), res.Note)
		default:
			r.log("ERROR", "iperf2 %s · %s → %s · %s · %s", pairTestNICLabel(t), t.Source(), t.Target(), t.Direction(), res.Note)
		}
		if ctx.Err() != nil {
			for j := i + 1; j < total; j++ {
				res := pairBaseResult(plan.Tests[j], plan.ThresholdPercent)
				res.Verdict = plugin.Error
				res.Note = "interrupted"
				recordPair(j, plan.Tests[j], res)
				errCount++
			}
			break
		}
	}
	close(stop)
	<-tickerDone

	summary := fmt.Sprintf("%d PASS · %d FAIL · %d SKIP", passCount, failCount, skipCount)
	if errCount > 0 {
		summary += fmt.Sprintf(" · %d ERROR", errCount)
	}
	agg := plugin.Data{
		Pairs: results,
		Metrics: map[string]float64{
			"pairs_total":   float64(total),
			"pairs_passed":  float64(passCount),
			"pairs_failed":  float64(failCount),
			"pairs_skipped": float64(skipCount),
			"pairs_error":   float64(errCount),
		},
	}
	if metrics := aggregateMetrics(map[string][]float64{
		"pairs_total": {float64(total)}, "pairs_passed": {float64(passCount)},
		"pairs_failed": {float64(failCount)}, "pairs_skipped": {float64(skipCount)},
		"pairs_error": {float64(errCount)},
	}); len(metrics) > 0 {
		agg.Metrics = map[string]float64{}
		for _, m := range metrics {
			agg.Metrics[m.Key] = m.Value
		}
	}
	findings, err := p.Analyze(ctx, agg, cc)
	checkVerdict := plugin.Error
	errText := ""
	if err != nil {
		errText = "analyze: " + err.Error()
	} else {
		v, jerr := p.Judge(ctx, findings, cc)
		if jerr != nil {
			errText = "judge: " + jerr.Error()
		} else {
			checkVerdict = v
		}
	}
	errMsgs := make([]string, 0)
	for _, res := range results {
		if res.Verdict == plugin.Error && res.Note != "" {
			errMsgs = append(errMsgs, res.Note)
		}
	}
	if len(errMsgs) > 0 {
		errText = strings.Join(errMsgs, "; ")
	}
	if errText != "" && checkVerdict != plugin.Error {
		checkVerdict = plugin.Error
	}

	// Final result order: low-bandwidth / failures first, then SKIP, then PASS.
	sortedPairs := append([]state.PairInfo(nil), pairs...)
	for i, res := range results {
		sortedPairs[i].ClientNIC = res.ClientNIC
		sortedPairs[i].ServerNIC = res.ServerNIC
		sortedPairs[i].SumMbps = res.SumMbps
		sortedPairs[i].BaselineMbps = res.BaselineMbps
		sortedPairs[i].UtilizationPercent = res.UtilizationPercent
		sortedPairs[i].Verdict = string(res.Verdict)
		sortedPairs[i].Note = res.Note
		sortedPairs[i].State = "done"
	}
	sort.SliceStable(sortedPairs, func(i, j int) bool {
		ri, rj := pairSeverityRank(sortedPairs[i].Verdict), pairSeverityRank(sortedPairs[j].Verdict)
		if ri != rj {
			return ri < rj
		}
		if sortedPairs[i].Verdict == string(plugin.Fail) && sortedPairs[i].UtilizationPercent != sortedPairs[j].UtilizationPercent {
			return sortedPairs[i].UtilizationPercent < sortedPairs[j].UtilizationPercent
		}
		return sortedPairs[i].Index < sortedPairs[j].Index
	})

	finish := time.Now()
	nodeMessages := map[string]string{}
	nodeVerdicts := map[string]string{}
	for _, rt := range r.rts {
		if checkVerdict == plugin.Error {
			nodeVerdicts[rt.node.Name] = string(plugin.Error)
		} else {
			nodeVerdicts[rt.node.Name] = string(plugin.Pass)
		}
		nodeMessages[rt.node.Name] = summary
	}
	for _, pair := range sortedPairs {
		if pair.Verdict == string(plugin.Error) {
			nodeVerdicts[pair.From] = string(plugin.Error)
			nodeVerdicts[pair.To] = string(plugin.Error)
		}
	}
	findingsInfo := toFindingInfo(findings)
	checkMessageText := summary
	if checkVerdict == plugin.Error && errText != "" {
		checkMessageText = errText
	} else if checkVerdict == plugin.Fail && len(findingsInfo) > 0 {
		// Keep the summary in the check line; the first low-bandwidth
		// finding is available in Findings for report/UI detail.
		checkMessageText = summary
	}
	r.st.Update(func(s *state.Snapshot) {
		ci := &s.Checks[idx]
		ci.State = state.CheckDone
		ci.Verdict = string(checkVerdict)
		ci.Progress = 1
		ci.RemainingSeconds = 0
		ci.ElapsedSeconds = finish.Sub(start).Seconds()
		ci.FinishedAt = finish.Format(time.RFC3339)
		ci.NodeVerdicts = nodeVerdicts
		ci.NodeMessages = nodeMessages
		ci.Metrics = aggregateMetrics(map[string][]float64{
			"pairs_total": {float64(total)}, "pairs_passed": {float64(passCount)},
			"pairs_failed": {float64(failCount)}, "pairs_skipped": {float64(skipCount)},
			"pairs_error": {float64(errCount)},
		})
		ci.Findings = findingsInfo
		ci.Error = errText
		ci.Evidence = ""
		ci.Pairs = sortedPairs
		ci.Message = checkMessageText
		for i := range s.Nodes {
			n := &s.Nodes[i]
			if n.CurrentCheck != c.Name {
				continue
			}
			n.CurrentCheck = ""
			n.CheckState = state.CheckDone
			n.Progress = 1
			n.Verdict = string(checkVerdict)
			n.Message = summary
		}
	})
	r.emit("%s %s · %s · %s", strings.ToUpper(string(checkVerdict)), c.Name, checkDisplayName(c.Name), summary)
	r.log(string(checkLogLevel(checkVerdict)), "%s %s · %s · %s", strings.ToUpper(string(checkVerdict)), c.Name, checkDisplayName(c.Name), summary)
	return checkVerdict
}

func pairSeverityRank(v string) int {
	switch v {
	case string(plugin.Error):
		return 0
	case string(plugin.Fail):
		return 1
	case string(plugin.Warn):
		return 2
	case string(plugin.Skip):
		return 3
	case string(plugin.Pass):
		return 4
	}
	return 5
}

func pairProgressMessage(t plugin.PairTest, res plugin.PairResult, done, total, perNIC int) string {
	pairNum := ((t.Index-1)%perNIC)/2 + 1
	totalPairs := perNIC / 2
	if totalPairs < 1 {
		totalPairs = 1
	}
	return fmt.Sprintf("NIC %s · pair %d/%d · %s (%s → %s) · %d/%d directions done",
		pairTestNICLabel(t), pairNum, totalPairs, t.Direction(), t.Source(), t.Target(), done, total)
}

func pairBaseResult(t plugin.PairTest, threshold float64) plugin.PairResult {
	return plugin.PairResult{
		NIC: t.NIC, ClientNIC: t.ClientNIC, ServerNIC: t.ServerNIC,
		From: t.Source(), To: t.Target(), Reverse: t.Reverse,
		Client: t.Client, Server: t.Server, ThresholdPercent: threshold,
	}
}

func pairTestNICLabel(t plugin.PairTest) string {
	if t.ClientNIC != "" && t.ServerNIC != "" && t.ClientNIC != t.ServerNIC {
		return t.ClientNIC + "→" + t.ServerNIC
	}
	return t.NIC
}

// pairResultFromData extracts the PairResult from the plugin client's Data,
// falling back to the classic sum/baseline/utilization metric keys.
func pairResultFromData(t plugin.PairTest, data plugin.Data, threshold float64) plugin.PairResult {
	res := pairBaseResult(t, threshold)
	if len(data.Pairs) > 0 {
		pr := data.Pairs[0]
		if pr.NIC == "" {
			pr.NIC = t.NIC
		}
		if pr.ClientNIC == "" {
			pr.ClientNIC = t.ClientNIC
		}
		if pr.ServerNIC == "" {
			pr.ServerNIC = t.ServerNIC
		}
		if pr.Client == "" {
			pr.Client = t.Client
		}
		if pr.Server == "" {
			pr.Server = t.Server
		}
		if pr.From == "" || pr.To == "" {
			pr.From, pr.To = t.Source(), t.Target()
		}
		pr.Reverse = t.Reverse
		if pr.ThresholdPercent == 0 {
			pr.ThresholdPercent = threshold
		}
		res = pr
	} else {
		res.SumMbps = data.Metrics["sum_mbps"]
		res.BaselineMbps = data.Metrics["baseline_mbps"]
		res.UtilizationPercent = data.Metrics["utilization_percent"]
		if res.Note == "" {
			res.Note = data.Labels["note"]
		}
	}
	if res.Verdict == "" {
		if res.BaselineMbps <= 0 {
			res.Verdict = plugin.Skip
			if res.Note == "" {
				res.Note = fmt.Sprintf("ethtool: no valid Speed on %s %s (retest required)", t.Source(), t.NIC)
			}
		} else {
			if res.UtilizationPercent == 0 && res.SumMbps > 0 {
				res.UtilizationPercent = res.SumMbps / res.BaselineMbps * 100
			}
			if res.UtilizationPercent >= threshold {
				res.Verdict = plugin.Pass
			} else {
				res.Verdict = plugin.Fail
				if res.Note == "" {
					res.Note = fmt.Sprintf("below %.0f%% target", threshold)
				}
			}
		}
	}
	if res.Verdict == plugin.Pass && res.Note == "" {
		res.Note = "within target"
	}
	if res.Verdict == plugin.Fail && res.Note == "" {
		res.Note = fmt.Sprintf("below %.0f%% target", threshold)
	}
	return res
}
