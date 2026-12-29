package server

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"orcabox/internal/overlay"
	"orcabox/internal/sysui"
)

type Register func(context.Context, *App) error

func Main(kind, version string, register Register) {
	admin := flag.Bool("admin", false, "打开管理员配置")
	headless := flag.Bool("headless", false, "仅启动本机服务，保持运行直至进程收到退出信号")
	data := flag.String("data-dir", "", "本地应用数据根目录")
	link := flag.String("url-file", "", "将本次启动链接写入新的本地文件，退出时移除")
	show := flag.Bool("version", false, "显示程序版本")
	flag.Parse()
	if *show {
		fmt.Println(version)
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	err := run(ctx, kind, version, register, *admin, *headless, *data, *link, sysui.Browser)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if !*headless {
			sysui.ShowError(err.Error())
		}
		os.Exit(1)
	}
}

func run(ctx context.Context, kind, version string, register Register, admin, headless bool, dir, link string, open func(string) error) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if dir == "" {
		home, err := os.UserConfigDir()
		if err != nil {
			return err
		}
		dir = filepath.Join(home, "OrcaBox")
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return err
	}
	c := Config{Kind: kind, Version: version, Dir: filepath.Join(dir, kind), Exe: exe}
	if !admin {
		b, clean, err := overlay.Load(exe, kind)
		if err != nil {
			return err
		}
		defer clean()
		c.Builtin = b
		if b != nil {
			c.Dir = filepath.Join(c.Dir, "user")
		}
	}
	a, err := New(c)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err = register(ctx, a); err != nil {
		return err
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer l.Close()
	host := l.Addr().String()
	addr := "http://" + host + "/#token=" + a.token
	srv := &http.Server{Handler: a.Handler(host), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 20 * time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10}
	srv.BaseContext = func(net.Listener) context.Context { return ctx }
	if link != "" {
		f, err := os.OpenFile(link, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		defer os.Remove(link)
		_, err = f.WriteString(addr + "\n")
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	}
	exited := make(chan error, 1)
	go func() { exited <- srv.Serve(l) }()
	if !headless {
		if err := open(addr); err != nil {
			headless = true
		}
	}
	if headless {
		fmt.Println(addr)
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	lastTick := time.Now()
wait:
	for {
		select {
		case <-ctx.Done():
			if t := a.tasks.find(a.tasks.activeID()); t != nil {
				t.cancel()
			}
			break wait
		case err = <-exited:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-tick.C:
			now := time.Now()
			if now.Sub(lastTick) > 30*time.Second {
				a.windows.wake(now)
			}
			lastTick = now
			if a.windows.idle(now) && !headless && a.tasks.writer.TryLock() {
				a.tasks.writer.Unlock()
				break wait
			}
		}
	}
	cancel()
	stop, stopCancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer stopCancel()
	_ = srv.Shutdown(stop)
	// Do not remove temporary assets while a committing install still uses them.
	a.tasks.writer.Lock()
	a.tasks.writer.Unlock()
	return nil
}
