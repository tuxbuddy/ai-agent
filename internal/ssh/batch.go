package ssh

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"strings"
	"time"

	"github.com/oekit/concurrency/fanout"
	"golang.org/x/crypto/ssh"
)

// ExecResult 单目标执行结果。
type ExecResult struct {
	// Target 规范化目标串（user@host:port，跳板链随池键记录）。
	Target string `json:"target" yaml:"target"`
	// Commands 实际执行的命令（审计留痕）。
	Commands []string `json:"commands" yaml:"commands"`
	// Output 合并的 stdout/stderr 输出（按命令分段）。
	Output string `json:"output" yaml:"output"`
	// Err 执行错误（连接/会话/非零退出）；成功为空。
	Err string `json:"err,omitempty" yaml:"err,omitempty"`
	// ExitCode 退出码；-1 = 未能取到（连接失败/超时）。
	ExitCode int `json:"exit_code" yaml:"exit_code"`
	// DurationMs 该目标全部命令的墙钟耗时。
	DurationMs int64 `json:"duration_ms" yaml:"duration_ms"`
	// Reused 连接是否命中池复用（诊断报告可观测复用收益）。
	Reused bool `json:"reused" yaml:"reused"`
}

// BatchSummary 多主机批诊断汇总（issue #4 验收第 1 条：一次会话内对
// 多个节点发起诊断并汇总）。
type BatchSummary struct {
	// TotalTargets / Succeeded / Failed 目标计数。
	TotalTargets int `json:"total_targets" yaml:"total_targets"`
	Succeeded    int `json:"succeeded" yaml:"succeeded"`
	Failed       int `json:"failed" yaml:"failed"`
	// ReusedConns 命中连接复用的目标数（对照 DialCount 观察复用收益）。
	ReusedConns int `json:"reused_conns" yaml:"reused_conns"`
	// ElapsedMs 整批墙钟耗时。
	ElapsedMs int64 `json:"elapsed_ms" yaml:"elapsed_ms"`
	// Concurrency 本次批次并发上限。
	Concurrency int `json:"concurrency" yaml:"concurrency"`
	// Results 按目标顺序排列的结果（与入参 targets 一一对应）。
	Results []ExecResult `json:"results" yaml:"results"`
}

// RunDiagnosticBatch 对多目标执行只读命令批（bounded 并发）。
//
// 调用方契约：commands 的只读性由工具层（internal/tools）用既有只读
// 验证器逐条把关后才允许进入本函数；本函数不做二次分类（职责单一），
// 但逐条结果携带退出码与错误便于汇总。
//
// 并发上限由 concurrency 决定（<=0 用池配置默认）。每个目标独占一个
// 池租约（同目标多通道复用同一 TCP 连接——认证/通道复用的价值点）。
func (p *Pool) RunDiagnosticBatch(ctx context.Context, targets []SshTarget, commands []string, concurrency int) (*BatchSummary, error) {
	if len(targets) == 0 {
		return nil, fmt.Errorf("目标列表为空")
	}
	if len(commands) == 0 {
		return nil, fmt.Errorf("命令列表为空")
	}
	if concurrency <= 0 {
		concurrency = p.cfg.concurrency()
	}
	if concurrency > len(targets) {
		concurrency = len(targets)
	}

	start := time.Now()
	results, _ := fanout.Map(ctx, targets, concurrency, func(_ context.Context, target SshTarget) (ExecResult, error) {
		return p.execOnTarget(ctx, target, commands), nil
	})

	summary := &BatchSummary{
		TotalTargets: len(targets),
		Concurrency:  concurrency,
		ElapsedMs:    time.Since(start).Milliseconds(),
		Results:      results,
	}
	for _, r := range results {
		if r.Err == "" {
			summary.Succeeded++
		} else {
			summary.Failed++
		}
		if r.Reused {
			summary.ReusedConns++
		}
	}
	return summary, nil
}

// execOnTarget 对单目标顺序执行命令批（每条命令一个会话/通道——
// 复用同一 TCP 连接；这正是池复用的收益点）。
func (p *Pool) execOnTarget(ctx context.Context, target SshTarget, commands []string) ExecResult {
	res := ExecResult{
		Target:   target.String(),
		Commands: append([]string(nil), commands...),
		ExitCode: -1,
	}
	start := time.Now()

	pc, err := p.Acquire(ctx, target)
	if err != nil {
		res.Err = fmt.Sprintf("连接失败: %v", err)
		res.DurationMs = time.Since(start).Milliseconds()
		return res
	}
	defer pc.Release()
	res.Reused = pc.Reused()

	var out bytes.Buffer
	var lastErr string
	exitCode := -1
	for _, cmd := range commands {
		if cerr := ctx.Err(); cerr != nil {
			lastErr = fmt.Sprintf("批次已取消: %v", cerr)
			break
		}
		code, cmdOut, rerr := p.runOne(ctx, pc.Client(), cmd)
		exitCode = code
		if out.Len() > 0 {
			out.WriteByte('\n')
		}
		out.WriteString("$ " + cmd + "\n" + strings.TrimRight(cmdOut, "\n"))
		if rerr != nil {
			lastErr = rerr.Error()
			// 非零退出视为该条失败但不中断批（诊断要看全貌）。
		}
	}

	res.Output = out.String()
	res.Err = lastErr
	res.ExitCode = exitCode
	res.DurationMs = time.Since(start).Milliseconds()
	return res
}

// runOne 在既有客户端上执行单条命令；返回 (exitCode, 合并输出, 错误)。
//
// 实现走 x/crypto 低层通道协议（OpenChannel("session") + exec 请求 +
// 手工聚合 stdout/stderr 与 exit-status），而不是 session.Run：
// 后者在「SSH-over-SSH 隧道」场景下，stdout 拷贝 goroutine 的启动时序
// 与链路抖动叠加时存在输出偶发丢失的边界（本地回归中经跳板链 30 次
// 循环复现，并由此收敛到本实现）；低层路径的读写次序完全由本函数
// 控制，无隐藏 goroutine 时序依赖。
//
// 命令超时（CommandTimeout）通过强制关闭通道实现——关闭会使读阻塞
// 解除并返回错误。
func (p *Pool) runOne(ctx context.Context, client *ssh.Client, cmd string) (int, string, error) {
	ch, reqs, err := client.OpenChannel("session", nil)
	if err != nil {
		return -1, "", fmt.Errorf("开新会话失败: %w", err)
	}
	defer ch.Close()

	ok, err := ch.SendRequest("exec", true, ssh.Marshal(struct{ Command string }{cmd}))
	if err != nil {
		return -1, "", fmt.Errorf("发送 exec 失败: %w", err)
	}
	if !ok {
		return -1, "", fmt.Errorf("远端拒绝了 exec 请求: %s", cmd)
	}

	// stdout/stderr 聚合（两路并发读；通道关闭即解除阻塞）。
	var (
		stdout bytes.Buffer
		stderr bytes.Buffer
		rdone  = make(chan struct{}) // stdout 读到 EOF/错误
	)
	go func() {
		defer close(rdone)
		_, _ = copyChannelToBuf(ch, &stdout)
	}()
	go func() {
		_, _ = copyChannelToBuf(ch.Stderr(), &stderr)
	}()

	// exit-status（真实 sshd 在 close 前必发；缺失 = ExitMissing 形态）。
	statusCh := make(chan int, 1)
	go func() {
		for r := range reqs {
			if r.Type == "exit-status" && len(r.Payload) >= 4 {
				statusCh <- int(binary.BigEndian.Uint32(r.Payload[:4]))
			}
			if r.WantReply {
				_ = r.Reply(false, nil)
			}
		}
	}()

	// 关闭通道以解除读阻塞（ctx 取消 / 超时路径）。
	abort := func(reason string) (int, string, error) {
		_ = ch.Close()
		<-rdone
		out := mergedOutput(&stdout, &stderr)
		return -1, out, fmt.Errorf("%s: %s", reason, strings.TrimSpace(out))
	}

	timer := time.NewTimer(p.cfg.commandTimeout())
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return abort(fmt.Sprintf("已取消(%v)", ctx.Err()))
		case <-timer.C:
			return abort(fmt.Sprintf("命令超时(>%s)", p.cfg.commandTimeout()))
		case code := <-statusCh:
			<-rdone // 等输出聚合完成（EOF 由服务端 close 触发，先于/伴随 status 送达）
			out := mergedOutput(&stdout, &stderr)
			if code != 0 {
				return code, out, fmt.Errorf("退出码 %d: %s", code, strings.TrimSpace(out))
			}
			return code, out, nil
		case <-rdone:
			// 读端先到 EOF（服务端未发 exit-status 即关闭）：
			// 短暂等待 status（同连接内 status 先于 close 送达，
			// 这里只可能是 goroutine 调度延迟）。
			grace := time.NewTimer(500 * time.Millisecond)
			for exitWaiting := true; exitWaiting; {
				select {
				case code := <-statusCh:
					out := mergedOutput(&stdout, &stderr)
					if code != 0 {
						return code, out, fmt.Errorf("退出码 %d: %s", code, strings.TrimSpace(out))
					}
					return code, out, nil
				case <-grace.C:
					out := mergedOutput(&stdout, &stderr)
					return -1, out, fmt.Errorf("远端未返回退出状态: %s", strings.TrimSpace(out))
				}
			}
		}
	}
}

// copyChannelToBuf 把读端拷贝到 buf，直到 EOF/错误。
func copyChannelToBuf(r interface{ Read([]byte) (int, error) }, buf *bytes.Buffer) (int64, error) {
	tmp := make([]byte, 32*1024)
	var total int64
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
			total += int64(n)
		}
		if err != nil {
			return total, err
		}
	}
}

// mergedOutput 合并 stdout 与 stderr（stderr 追加在后，带标注）。
func mergedOutput(stdout, stderr *bytes.Buffer) string {
	out := stdout.String()
	if stderr.Len() > 0 {
		if out != "" {
			out += "\n"
		}
		out += "[stderr] " + strings.TrimRight(stderr.String(), "\n")
	}
	return out
}
