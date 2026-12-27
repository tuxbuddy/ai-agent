package shell

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/tuxbuddy/ai-agent/internal/mode"
)

func hostParams(args string) (mode.ListNodesParams, bool) {
	p := mode.ListNodesParams{Page: 1, PageSize: 50}
	fields := strings.Fields(args)
	if len(fields) > 3 {
		return p, false
	}
	for i, f := range fields {
		if f == "-" && i < 2 {
			continue
		}
		id, err := strconv.ParseUint(f, 10, 64)
		if err != nil || id == 0 || strconv.FormatUint(id, 10) != f {
			return p, false
		}
		switch i {
		case 0:
			p.ProjectID = id
		case 1:
			p.ClusterID = id
		case 2:
			if id > 1000000 {
				return p, false
			}
			p.Page = int(id)
		}
	}
	return p, true
}

func hostRows(page *mode.NodeListPage) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\r\nManage · 共 %d 台 · 第 %d 页 · 本页 %d 台\r\n", page.Total, page.Page, len(page.Nodes))
	if len(page.Nodes) > 0 {
		b.WriteString("ID\t项目\t集群\t主机名\t架构\t状态\r\n")
	}
	for _, h := range page.Nodes {
		// Host labels originate on remote machines. Quote all control characters.
		fmt.Fprintf(&b, "%d\t%d\t%d\t%.100q\t%.30q\t%.20q\r\n", h.ID, h.ProjectID, h.ClusterID, h.Hostname, h.Arch, h.Online)
	}
	return b.String()
}

func (s *PTYShell) handleHosts(args string) {
	p, ok := hostParams(args)
	if !ok {
		fmt.Fprint(os.Stdout, "\r\n用法  :hosts [项目编号 [集群编号 [页码]]]\r\n")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	fetch := s.agent.HostPage
	if s.inventory != nil {
		fetch = s.inventory.ListNodes
	}
	page, err := fetch(ctx, p)
	if err != nil {
		fmt.Fprint(os.Stdout, "\r\n无法读取 Manage 资产，请检查运行模式、登录态和权限。\r\n")
		return
	}
	fmt.Fprint(os.Stdout, hostRows(page))
}
