package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/tuxbuddy/ai-agent/internal/config"
	"github.com/tuxbuddy/ai-agent/internal/mode"
	"golang.org/x/term"
)

const maxManageToken = 16384

func readPersonalToken(in *os.File, prompt io.Writer) (string, error) {
	var b []byte
	var err error
	if term.IsTerminal(int(in.Fd())) {
		fmt.Fprint(prompt, "Manage 个人访问令牌（输入不回显）> ")
		b, err = term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(prompt)
	} else {
		b, err = io.ReadAll(io.LimitReader(in, maxManageToken+3))
	}
	defer clear(b)
	raw := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	if err != nil || len(raw) == 0 || len(raw) > maxManageToken || strings.HasPrefix(raw, "msk_") ||
		strings.IndexFunc(raw, func(r rune) bool { return r < '!' || r > '~' }) != -1 {
		return "", errors.New("请使用本人的 Manage 登录令牌")
	}
	return raw, nil
}

func sessionEndpoint(endpoint string) bool {
	u, err := url.Parse(endpoint)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery && u.Fragment == ""
}

// Verify the personal session before starting the PTY. The shell child never
// receives this token in its arguments, files or environment.
func startManageSession(path string, in *os.File, out io.Writer) (*mode.ManageClient, error) {
	cfg, err := config.LoadConfig(path)
	if err != nil {
		return nil, errors.New("无法读取终端配置")
	}
	r, err := cfg.ResolveMode()
	if err != nil || r.Validate() != nil || !r.Mode.UsesHostAssets() || !sessionEndpoint(r.Manage.BaseURL) {
		return nil, errors.New("请设置 hybrid 或 managed 模式及可信的 Manage HTTPS 地址")
	}
	if r.Manage.Token != "" {
		return nil, errors.New("独立会话不接受预置 Manage 令牌，请移除配置和环境中的令牌")
	}
	endpoint, _ := url.Parse(r.Manage.BaseURL)
	fmt.Fprintln(out, "Manage", endpoint.Scheme+"://"+endpoint.Host)
	token, err := readPersonalToken(in, out)
	if err != nil {
		return nil, err
	}
	mc := r.Manage
	mc.Token = token
	client, err := mode.NewManageClient(mc, config.BuildSSRFGuardConfig(cfg.Security))
	if err != nil {
		return nil, errors.New("无法创建 Manage 客户端")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	page, err := client.ListNodes(ctx, mode.ListNodesParams{Page: 1, PageSize: 50})
	if err != nil {
		return nil, errors.New("Manage 资产读取失败，请检查登录态、网络和个人权限")
	}
	fmt.Fprintf(out, "Manage 已连接，可见主机 %d 台。输入 :hosts 查看。\n", page.Total)
	return client, nil
}
