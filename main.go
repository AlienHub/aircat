package main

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
	"strings"
	"syscall"
	"time"
)

const defaultAddress = "127.0.0.1:18888"

const usage = `Usage:
  aircat serve [-listen 127.0.0.1:18888] [-data DIR]

Server: AGENTHUB_ADMIN_TOKEN, AGENTHUB_MCP_TOKEN, AGENTHUB_PUBLIC_URL
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "aircat:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		_, err := fmt.Fprint(os.Stdout, usage)
		return err
	}
	if args[0] == "serve" {
		return serve(ctx, args[1:])
	}
	return fmt.Errorf("unknown command %q (see aircat --help)", args[0])
}

func serve(ctx context.Context, args []string) error {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	address := flags.String("listen", defaultAddress, "HTTP listen address")
	dataDir := flags.String("data", filepath.Join(configDir, "agenthub"), "gateway data directory")
	desktopReady := flags.Bool("desktop-ready", false, "report readiness to the parent desktop app on stdout")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: aircat serve [-listen ADDRESS] [-data DIR]")
	}
	host, _, err := net.SplitHostPort(*address)
	if err != nil {
		return err
	}
	admin := os.Getenv("AGENTHUB_ADMIN_TOKEN")
	mcpToken := os.Getenv("AGENTHUB_MCP_TOKEN")
	if mcpToken != "" && (admin == "" || mcpToken == admin) {
		return errors.New("configure separate AGENTHUB_ADMIN_TOKEN and AGENTHUB_MCP_TOKEN values for the gateway")
	}
	if !isLoopback(host) && (admin == "" || mcpToken == "") {
		return errors.New("set AGENTHUB_ADMIN_TOKEN and AGENTHUB_MCP_TOKEN when listening outside loopback")
	}
	publicURL := strings.TrimRight(os.Getenv("AGENTHUB_PUBLIC_URL"), "/")
	if publicURL != "" {
		if _, err := serviceURL(publicURL); err != nil {
			return fmt.Errorf("AGENTHUB_PUBLIC_URL: %w", err)
		}
	}
	gateway, err := openGateway(*dataDir, mcpToken)
	if err != nil {
		return err
	}
	defer gateway.close()
	if isLoopback(host) && admin != "" {
		gateway.keychain = platformKeychain()
	}
	listener, err := net.Listen("tcp", *address)
	if err != nil {
		if *desktopReady && errors.Is(err, syscall.EADDRINUSE) {
			_, _ = fmt.Fprintln(os.Stdout, "aircat-port-in-use")
		}
		return err
	}
	defer listener.Close()
	if publicURL == "" && isLoopback(host) {
		publicURL = "http://" + listener.Addr().String()
	}
	h := hub{publicURL: publicURL, admin: admin, gateway: gateway}
	server := &http.Server{Handler: h.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: time.Minute}
	defer server.Close()
	go gateway.runDiscovery()
	if *desktopReady {
		if _, err := fmt.Fprintln(os.Stdout, "aircat-ready "+listener.Addr().String()); err != nil {
			return fmt.Errorf("report desktop readiness: %w", err)
		}
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	fmt.Fprintln(os.Stderr, "aircat listening on "+listener.Addr().String())
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func newHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}
