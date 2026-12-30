package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

//go:embed config.example.json
var exampleConfig []byte

var _ embed.FS

func defaultPaths() (string, string) {
	root := executableDir()
	return filepath.Join(root, "config.json"), filepath.Join(root, "state.json")
}

func printUsage() {
	fmt.Print(`Qoder CN 每日签到

用法:
  agent-checkin run        [--config CONFIG] [--state STATE] [--dry-run] [--quiet]
  agent-checkin status     [--config CONFIG] [--state STATE]
  agent-checkin init-config [--config CONFIG]
  agent-checkin login      [--config CONFIG] [--name NAME] [--no-browser] [--timeout SECONDS]
  agent-checkin web-passwd [--password PASSWORD] [--auth-file FILE]
  agent-checkin serve      [--addr ADDR] [--config CONFIG] [--state STATE] [--auth-file FILE] [--no-scheduler]
  agent-checkin version

说明:
  run          对 config.json 里的所有账号执行每日签到(幂等,已领取自动跳过)
  status       查看最近运行和各账号状态
  init-config  生成配置模板 config.json
  login        浏览器登录(device flow),自动把 token 写入 config.json
  web-passwd   创建或重置网页控制台管理员密码(留空则自动生成)
  serve        启动网页控制台与内置定时调度(默认监听 127.0.0.1:8686)
`)
}

func parseFlags(fs *flag.FlagSet, args []string) {
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			os.Exit(0)
		}
		os.Exit(2)
	}
}

func cmdRun(args []string) {
	defConfig, defState := defaultPaths()
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	configPath := fs.String("config", defConfig, "配置文件路径")
	statePath := fs.String("state", defState, "状态文件路径")
	dryRun := fs.Bool("dry-run", false, "只检查活动状态,不实际领取")
	quietFlag := fs.Bool("quiet", false, "仅输出错误")
	parseFlags(fs, args)

	setupLogging(*quietFlag)
	cfg, err := loadConfig(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	summary := runAll(cfg, *dryRun, *statePath)
	title, content := formatSummary(summary)
	fmt.Printf("\n%s\n%s\n", title, content)
	if summary.Failed > 0 {
		os.Exit(1)
	}
}

func cmdStatus(args []string) {
	defConfig, defState := defaultPaths()
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	configPath := fs.String("config", defConfig, "配置文件路径")
	statePath := fs.String("state", defState, "状态文件路径")
	quietFlag := fs.Bool("quiet", false, "仅输出错误")
	parseFlags(fs, args)

	setupLogging(*quietFlag)
	cfg, err := loadConfig(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	printStatus(cfg, *statePath)
}

func cmdInitConfig(args []string) {
	defConfig, _ := defaultPaths()
	fs := flag.NewFlagSet("init-config", flag.ContinueOnError)
	configPath := fs.String("config", defConfig, "配置文件路径")
	parseFlags(fs, args)

	target := *configPath
	if _, err := os.Stat(target); err == nil {
		fmt.Fprintf(os.Stderr, "[跳过] %s 已存在,不覆盖\n", target)
		os.Exit(1)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(target, exampleConfig, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Printf("已生成配置模板: %s(请编辑填入 token)\n", target)
}

func cmdWebPasswd(args []string) {
	fs := flag.NewFlagSet("web-passwd", flag.ContinueOnError)
	password := fs.String("password", "", "管理员密码(留空自动生成强密码)")
	authPath := fs.String("auth-file", defaultAuthPath(), "认证文件路径")
	iterations := fs.Int("iterations", defaultPBKDF2Iter, "PBKDF2 迭代次数")
	parseFlags(fs, args)

	pw := *password
	generated := false
	if pw == "" {
		pw = generatePassword(24)
		generated = true
	}
	if err := writeNewAuthFile(*authPath, pw, *iterations); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if generated {
		fmt.Printf("已生成控制台登录密码: %s\n", pw)
	} else {
		fmt.Println("已更新控制台登录密码")
	}
	fmt.Printf("认证文件: %s\n", *authPath)
}

func cmdServe(args []string) {
	defConfig, defState := defaultPaths()
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8686", "监听地址，例如 0.0.0.0:80")
	configPath := fs.String("config", defConfig, "配置文件路径")
	statePath := fs.String("state", defState, "状态文件路径")
	authPath := fs.String("auth-file", defaultAuthPath(), "控制台认证文件路径")
	tlsCert := fs.String("tls-cert", "", "HTTPS 证书文件(可选)")
	tlsKey := fs.String("tls-key", "", "HTTPS 私钥文件(可选)")
	noScheduler := fs.Bool("no-scheduler", false, "关闭内置定时调度")
	parseFlags(fs, args)

	if err := runWebServer(*addr, *configPath, *statePath, *authPath, *tlsCert, *tlsKey, !*noScheduler); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func cmdLogin(args []string) {
	defConfig, _ := defaultPaths()
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	configPath := fs.String("config", defConfig, "配置文件路径")
	name := fs.String("name", "", "账号备注名(与已有账号同名则更新)")
	noBrowser := fs.Bool("no-browser", false, "不自动打开浏览器,仅打印登录链接")
	timeoutSeconds := fs.Int("timeout", deviceLoginWait, "等待登录确认的秒数")
	quietFlag := fs.Bool("quiet", false, "仅输出错误")
	parseFlags(fs, args)

	setupLogging(*quietFlag)
	if _, err := loginAndSave(*configPath, *name, *noBrowser, *timeoutSeconds); err != nil {
		fmt.Fprintf(os.Stderr, "[登录失败] %v\n", err)
		os.Exit(1)
	}
}

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		args = []string{"run"}
	}
	switch args[0] {
	case "run":
		cmdRun(args[1:])
	case "status":
		cmdStatus(args[1:])
	case "init-config":
		cmdInitConfig(args[1:])
	case "login":
		cmdLogin(args[1:])
	case "serve":
		cmdServe(args[1:])
	case "web-passwd":
		cmdWebPasswd(args[1:])
	case "help", "-h", "--help":
		printUsage()
	case "version", "-v", "--version":
		fmt.Println("agent-checkin 1.1.0")
	default:
		if strings.HasPrefix(args[0], "-") {
			cmdRun(args)
			return
		}
		fmt.Fprintf(os.Stderr, "未知命令: %s\n\n", args[0])
		printUsage()
		os.Exit(2)
	}
}
