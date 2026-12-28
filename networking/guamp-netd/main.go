package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
)

var version = "0.1.0-dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "GUAMP_NETD_ERROR:", err)
		os.Exit(1)
	}
}

func run() error {
	configPath := flag.String(
		"config",
		"/data/adb/homeserver/lab/config/netd.json",
		"configuration file",
	)

	flag.Parse()

	if flag.NArg() != 1 {
		return fmt.Errorf(
			"usage: guamp-netd [-config PATH] version|check|doctor|inventory|watch|preflight|setup|serve",
		)
	}

	action := flag.Arg(0)

	if action == "version" {
		fmt.Println("guamp-netd", version)
		return nil
	}

	if action != "check" && action != "doctor" && action != "inventory" && action != "watch" && action != "preflight" && action != "setup" && action != "serve" {
		return fmt.Errorf("unknown command: %s", action)
	}

	cfg, err := LoadConfig(*configPath)
	if err != nil {
		return err
	}

	fmt.Println("CONFIG_VALIDATION_OK")

	if action == "check" {
		return nil
	}

	if os.Geteuid() != 0 {
		return fmt.Errorf("doctor requires root")
	}

	lock, err := AcquireLock(
		filepath.Join(cfg.BaseDir, "run", "guamp-netd.lock"),
	)
	if err != nil {
		return err
	}
	defer lock.Close()

	fmt.Println("INSTANCE_LOCK_OK")

	ns, err := InspectNamespace(cfg)
	if err != nil {
		return err
	}

	fmt.Printf("DOCKER_PID=%d\n", ns.DockerPID)
	fmt.Printf("DOCKER_EXE=%s\n", ns.Executable)
	fmt.Printf("HOST_MNT=%s\n", ns.HostMount)
	fmt.Printf("HOST_NET=%s\n", ns.HostNetwork)
	fmt.Printf("SELF_NET=%s\n", ns.SelfNetwork)
	fmt.Printf("DOCKER_MNT=%s\n", ns.DockerMount)
	fmt.Printf("DOCKER_NET=%s\n", ns.DockerNetwork)

	fmt.Println("NAMESPACE_VALIDATION_OK")

	for _, name := range []string{
		"ip",
		"iptables",
		"iptables-save",
		"iptables-restore",
		"ip6tables",
	} {
		path, err := exec.LookPath(name)
		if err != nil {
			return err
		}
		fmt.Printf("TOOL %s=%s\n", name, path)
	}

	info, err := os.Stat(cfg.DockerSocket)
	if err != nil {
		return err
	}

	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("Docker endpoint is not a Unix socket")
	}

	fmt.Println("DOCKER_SOCKET_OK")

	if action == "serve" {
		ctx, cancel := signal.NotifyContext(
			context.Background(),
			os.Interrupt,
			syscall.SIGTERM,
		)
		defer cancel()

		fmt.Println("===== GUAMP SERVICE STARTING =====")

		preflight := func(ctx context.Context, cfg *Config) error {
			_, err := validatePublisherPrerequisites(ctx, cfg)
			return err
		}
		if err := runPublisherCommand(ctx, cfg, preflight, DockerPublishServe); err != nil {
			if ctx.Err() != nil {
				fmt.Println("GUAMP_SERVICE_STOPPED")
				return nil
			}
			return err
		}
		return nil
	}

	if action == "setup" {
		ctx := context.Background()

		fmt.Println("===== UPLINK PREFLIGHT =====")
		if err := UplinkPreflight(ctx, cfg); err != nil {
			return fmt.Errorf("uplink preflight failed: %w", err)
		}

		fmt.Println("===== APPLYING UPLINK =====")
		return NewUplinkManager(cfg).Setup(ctx)
	}

	if action == "preflight" {
		return UplinkPreflight(context.Background(), cfg)
	}

	if action == "watch" {
		ctx, cancel := signal.NotifyContext(
			context.Background(),
			os.Interrupt,
			syscall.SIGTERM,
		)
		defer cancel()

		err := DockerWatch(ctx, cfg)

		if ctx.Err() != nil {
			fmt.Println("DOCKER_EVENT_WATCH_STOPPED")
			return nil
		}

		return err
	}

	if action == "inventory" {
		return DockerInventory(context.Background(), cfg)
	}

	runner := Runner{
		Timeout: time.Duration(
			cfg.Reconcile.CommandTimeout,
		) * time.Second,
	}

	ctx := context.Background()

	for _, args := range [][]string{
		{"ip", "-4", "addr", "show", "dev", cfg.Uplink.Interface},
		{"iptables", "--version"},
		{"iptables-restore", "--version"},
		{cfg.BusyBox, "nsenter", "-t",
			fmt.Sprint(ns.DockerPID), "-n", "ip", "link", "show"},
	} {
		out, err := runner.Run(ctx, args[0], args[1:]...)
		if err != nil {
			return err
		}
		fmt.Println(out)
	}

	fmt.Println("COMMAND_EXECUTION_OK")
	fmt.Println("GUAMP_NETD_DOCTOR_OK")

	return nil
}
