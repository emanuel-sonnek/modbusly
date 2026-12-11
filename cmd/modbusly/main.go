// Command modbusly serves the Modbusly web UI and its HTTP API, a Modbus
// TCP client and diagnostic tool, on a loopback address unless network
// exposure is explicitly allowed.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/access"
	"github.com/emanuel-sonnek/modbusly/internal/device"
	"github.com/emanuel-sonnek/modbusly/internal/webui"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// defaultListen is provisional until the default port is decided (open
// decision in the roadmap). A variable only so that tests can choose
// another one.
var defaultListen = "127.0.0.1:7502"

// fallbackPorts is how many ports after the default one are tried, in
// order, when the default port is in use and no address was chosen.
const fallbackPorts = 10

// Environment variables. tokenEnv sets the launch token; the others set the
// default of the flag they are named after, so that a container image can
// be configured without a command line (docs/podman.md). A flag given on
// the command line takes precedence. --allow-remote has no variable:
// serving on the network always needs the flag.
const (
	tokenEnv        = "MODBUSLY_TOKEN"
	listenEnv       = "MODBUSLY_LISTEN"
	allowedHostsEnv = "MODBUSLY_ALLOWED_HOSTS"
	configDirEnv    = "MODBUSLY_CONFIG_DIR"
)

// healthTimeout bounds the whole request of the healthcheck command.
const healthTimeout = 3 * time.Second

// Exit codes.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

func main() {
	// SIGHUP arrives when the terminal window closes; stopping cleanly then
	// also removes the browser start file that holds the token.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	if code != exitOK && ownConsole() {
		// Started by a double-click: keep the message readable.
		fmt.Fprint(os.Stderr, "\nPress Enter to close this window.")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
	os.Exit(code)
}

// options are the parsed command line of the server.
type options struct {
	listen       string
	allowRemote  bool
	allowedHosts []string
	// token is the launch token from --token or MODBUSLY_TOKEN; empty
	// means a random one is generated.
	token string
	// configDir holds the device file; empty means the user
	// configuration directory.
	configDir string
	// noBrowser keeps Modbusly from opening the launch URL in the
	// default browser.
	noBrowser bool
}

// hostList collects the values of a repeatable flag.
type hostList []string

func (h *hostList) String() string { return strings.Join(*h, ",") }

func (h *hostList) Set(v string) error {
	*h = append(*h, v)
	return nil
}

// run executes the command line args and returns the process exit code.
// getenv reads the environment. The server runs until ctx is cancelled.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "version":
			return runVersion(args[1:], stdout, stderr)
		case "healthcheck":
			return runHealthcheck(ctx, args[1:], getenv, stdout, stderr)
		}
	}

	var opts options
	fs := flag.NewFlagSet("modbusly", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&opts.listen, "listen", defaultListen, "")
	fs.BoolVar(&opts.allowRemote, "allow-remote", false, "")
	fs.Var((*hostList)(&opts.allowedHosts), "allowed-host", "")
	fs.StringVar(&opts.token, "token", "", "")
	fs.StringVar(&opts.configDir, "config-dir", "", "")
	fs.BoolVar(&opts.noBrowser, "no-browser", false, "")
	if code, ok := parseFlags(fs, args, stdout, stderr); !ok {
		return code
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	if set["config-dir"] && opts.configDir == "" {
		return usageError(stderr, "--config-dir must name a directory")
	}
	if fs.NArg() > 0 {
		return usageError(stderr, fmt.Sprintf("unexpected argument %q", fs.Arg(0)))
	}
	listenFromEnv := false
	if v := getenv(listenEnv); !set["listen"] && v != "" {
		opts.listen, listenFromEnv = v, true
	}
	if !set["config-dir"] {
		opts.configDir = getenv(configDirEnv)
	}
	// The configuration file sets what neither a flag nor the environment
	// set. Without a configuration directory there is no file, and saved
	// devices are unavailable.
	dir, dirErr := configDir(opts.configDir)
	var cfg fileConfig
	var cfgPath string
	if dirErr == nil {
		var err error
		if cfg, cfgPath, err = loadConfig(dir); err != nil {
			return usageError(stderr, err.Error())
		}
	}
	listenFromFile := false
	if !set["listen"] && !listenFromEnv && cfg.Listen != nil {
		opts.listen, listenFromFile = *cfg.Listen, true
	}
	if !set["no-browser"] {
		opts.noBrowser = noBrowserFromEnv(getenv)
	}
	envHosts := splitList(getenv(allowedHostsEnv))
	if _, err := access.NewPolicy(1, envHosts, nil); err != nil {
		return usageError(stderr, fmt.Sprintf("%s: %v", allowedHostsEnv, err))
	}
	if opts.token == "" {
		opts.token = getenv(tokenEnv)
	}
	if opts.token != "" && len(opts.token) < access.MinTokenLength {
		return usageError(stderr, fmt.Sprintf("the launch token (--token or %s) must have at least %d characters", tokenEnv, access.MinTokenLength))
	}
	if err := checkListenAddr(opts.listen, opts.allowRemote); err != nil {
		switch {
		case listenFromEnv:
			return usageError(stderr, fmt.Sprintf("%s: %v", listenEnv, err))
		case listenFromFile:
			return usageError(stderr, fmt.Sprintf("%s: \"listen\": %v", cfgPath, err))
		}
		return usageError(stderr, err.Error())
	}
	// Checked here as well, so that a wrong entry is a usage error before
	// anything listens; the port does not matter for the syntax.
	if _, err := access.NewPolicy(1, opts.allowedHosts, nil); err != nil {
		return usageError(stderr, err.Error())
	}
	opts.allowedHosts = append(opts.allowedHosts, envHosts...)

	logger := slog.New(slog.NewTextHandler(stderr, nil))
	if listenFromFile {
		logger.Info("using the listen address of the configuration file", "file", cfgPath, "listen", opts.listen)
	}
	ln, err := listen(ctx, opts.listen, set["listen"] || listenFromEnv || listenFromFile, logger, stderr)
	if err != nil {
		return exitError
	}
	bound, err := checkBoundAddr(ln.Addr(), opts.allowRemote)
	if err != nil {
		ln.Close()
		fmt.Fprintf(stderr, "modbusly: %v\n", err)
		return exitError
	}
	exposed := !bound.IP.IsLoopback()
	if !webui.Embedded {
		logger.Warn("this binary was built without the web interface and serves a placeholder page; build it with scripts/build.sh")
	}

	devices := deviceStore(dir, dirErr, logger)
	reachable := reachableAddrs(bound)
	generated := opts.token == ""
	if generated {
		opts.token = access.NewToken()
	}
	st, err := newSite(siteConfig{
		port:    uint16(bound.Port),
		hosts:   append(hostsOf(reachable, exposed), opts.allowedHosts...),
		token:   opts.token,
		exposed: exposed,
		logger:  logger,
		ui:      webui.Handler(webui.Assets()),
		devices: devices,
	})
	if err != nil {
		ln.Close()
		fmt.Fprintf(stderr, "modbusly: %v\n", err)
		return exitError
	}

	if exposed {
		logger.Warn("serving on the network: anyone who can reach these addresses and has the launch token can read and write Modbus devices through Modbusly; HTTP traffic is not encrypted",
			"addresses", reachable)
	}
	launch := printBanner(stderr, bound, generated, opts.token)
	// Never for a server on the network: the browser that should open it
	// is usually on another machine, and in a container there is none.
	if !opts.noBrowser && !exposed && !opts.allowRemote {
		cleanup, err := openBrowser(getenv, launch)
		defer cleanup()
		if err != nil {
			logger.Info("the browser was not opened; open the address above", "reason", err.Error())
		} else {
			fmt.Fprint(stderr, "Your browser should open Modbusly now. If it does not, open the address above.\n\n")
		}
	}

	err = st.run(ctx, ln)
	if err != nil {
		logger.Error("server stopped", "error", err)
		return exitError
	}
	logger.Info("Modbusly stopped")
	return exitOK
}

// deviceStore returns the store of the saved devices in the configuration
// directory dir, which configDir returned with dirErr. Without one, saved
// devices are unavailable and nil is returned; everything else works.
func deviceStore(dir string, dirErr error, logger *slog.Logger) *device.Store {
	if dirErr != nil {
		logger.Warn("saved devices are unavailable: no user configuration directory; set one with --config-dir", "error", dirErr)
		return nil
	}
	store := device.NewStore(dir)
	logger.Info("devices are saved only when you save one", "file", store.Path())
	return store
}

// printBanner prints the launch URL and returns it with the token. A
// generated token is printed, because this is how the user receives it
// (ADR 0001); a token the user set is not repeated.
func printBanner(w io.Writer, bound *net.TCPAddr, generated bool, token string) string {
	host := bound.String()
	if bound.IP.IsUnspecified() {
		host = net.JoinHostPort("127.0.0.1", strconv.Itoa(bound.Port))
	}
	shown := "<your token>"
	if generated {
		// Generated tokens are URL-safe; this is the URL that is returned.
		shown = url.QueryEscape(token)
	}
	base := "http://" + host + "/session?token="
	fmt.Fprintf(w, "\nModbusly %s is running. Open this address in your browser to start a session:\n\n    %s%s\n\n", version, base, shown)
	if generated {
		fmt.Fprint(w, "The address contains a secret that changes on every start; do not share it. Press Ctrl+C to stop.\n\n")
	} else {
		fmt.Fprintf(w, "The token is the one set with --token or %s. Press Ctrl+C to stop.\n\n", tokenEnv)
	}
	return base + url.QueryEscape(token)
}

// listen opens the listener on addr. When the user chose no address
// (explicit is false) and the default port is in use, it says so if
// something that answers like Modbusly is serving there, and otherwise
// tries the next fallbackPorts ports on the same loopback address. Any
// other error, such as a missing permission, is reported as it is. Errors
// are reported on stderr.
func listen(ctx context.Context, addr string, explicit bool, logger *slog.Logger, stderr io.Writer) (net.Listener, error) {
	lc := new(net.ListenConfig)
	ln, err := lc.Listen(ctx, "tcp", addr)
	if err == nil || explicit || !addrInUse(err) {
		if err != nil {
			fmt.Fprintf(stderr, "modbusly: cannot listen on %s: %v\nChoose another address with --listen or %s.\n", addr, err, listenEnv)
		}
		return ln, err
	}
	// The probe cannot prove that the answer comes from this user's
	// Modbusly: another program can send the same headers. So the message
	// points to the tab and window the user already has, never to the
	// address.
	if isModbusly(ctx, addr) {
		fmt.Fprintf(stderr, "modbusly: %s is in use by a program that answers like Modbusly, so Modbusly is probably already running.\n"+
			"Use the browser tab it opened or the address printed in its window; to start it again, stop it first with Ctrl+C in that window.\n", addr)
		return nil, err
	}
	host, portText, serr := net.SplitHostPort(addr)
	port, perr := strconv.Atoi(portText)
	if serr != nil || perr != nil {
		fmt.Fprintf(stderr, "modbusly: cannot listen on %s: %v\nChoose another address with --listen or %s.\n", addr, err, listenEnv)
		return nil, err
	}
	for p := port + 1; p <= port+fallbackPorts && p <= 65535; p++ {
		next := net.JoinHostPort(host, strconv.Itoa(p))
		if l, nerr := lc.Listen(ctx, "tcp", next); nerr == nil {
			logger.Warn("the default port is in use by another program; using the next free port. Addresses saved with the default port now reach that program, not Modbusly",
				"default", addr, "address", next)
			return l, nil
		}
	}
	fmt.Fprintf(stderr, "modbusly: cannot listen on %s or the %d ports after it: %v\nChoose another address with --listen or %s.\n", addr, fallbackPorts, err, listenEnv)
	return nil, err
}

// addrInUse reports whether err says that the address is already in use.
// Windows reports WSAEADDRINUSE (10048), which syscall.EADDRINUSE does not
// match there.
func addrInUse(err error) bool {
	if errors.Is(err, syscall.EADDRINUSE) {
		return true
	}
	return runtime.GOOS == "windows" && errors.Is(err, syscall.Errno(10048))
}

// isModbusly reports whether a Modbusly server answers on addr: HEAD /
// answers 200 OK with Modbusly's Content-Security-Policy.
func isModbusly(ctx context.Context, addr string) bool {
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, "http://"+addr+"/", nil)
	if err != nil {
		return false
	}
	client := &http.Client{
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusOK && resp.Header.Get("Content-Security-Policy") == access.ContentSecurityPolicy
}

// reachableAddrs returns the addresses the server can be reached on: the
// bound address, or for an unspecified address the unicast addresses of
// every interface.
func reachableAddrs(bound *net.TCPAddr) []string {
	if !bound.IP.IsUnspecified() {
		return []string{bound.String()}
	}
	var out []string
	ifaddrs, err := net.InterfaceAddrs()
	if err != nil {
		return []string{bound.String()}
	}
	for _, a := range ifaddrs {
		ipnet, ok := a.(*net.IPNet)
		if !ok || ipnet.IP.IsLinkLocalUnicast() || ipnet.IP.IsMulticast() {
			continue
		}
		// An IPv4 wildcard listener does not serve IPv6.
		if bound.IP.To4() != nil && ipnet.IP.To4() == nil {
			continue
		}
		out = append(out, net.JoinHostPort(ipnet.IP.String(), strconv.Itoa(bound.Port)))
	}
	return out
}

// hostsOf returns the IP addresses the Host check accepts in addition to
// the loopback names when the server is exposed: the reachable addresses
// themselves. IP literals cannot be used for DNS rebinding, which needs a
// name the attacker controls.
func hostsOf(reachable []string, exposed bool) []string {
	if !exposed {
		return nil
	}
	var hosts []string
	for _, a := range reachable {
		if ap, err := netip.ParseAddrPort(a); err == nil && !ap.Addr().IsLoopback() {
			hosts = append(hosts, a)
		}
	}
	return hosts
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("modbusly version", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if code, ok := parseFlags(fs, args, stdout, stderr); !ok {
		return code
	}
	if fs.NArg() > 0 {
		return usageError(stderr, fmt.Sprintf("unexpected argument %q", fs.Arg(0)))
	}

	ui := "embedded"
	if !webui.Embedded {
		ui = "not included (placeholder page)"
	}
	fmt.Fprintf(stdout, "modbusly %s\nweb interface: %s\n", version, ui)
	return exitOK
}

// runHealthcheck checks that a server listening on the address of --listen,
// MODBUSLY_LISTEN, the configuration file (in MODBUSLY_CONFIG_DIR or the
// user configuration directory) or the default serves the web interface,
// for container health checks: the image has no shell or curl. It sends
// one HEAD / to the loopback address for an unspecified host, bounded by
// healthTimeout, and exits with exitOK only for 200 OK.
func runHealthcheck(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("modbusly healthcheck", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	listen := fs.String("listen", "", "")
	if code, ok := parseFlags(fs, args, stdout, stderr); !ok {
		return code
	}
	if fs.NArg() > 0 {
		return usageError(stderr, fmt.Sprintf("unexpected argument %q", fs.Arg(0)))
	}
	addr := *listen
	if addr == "" {
		addr = getenv(listenEnv)
	}
	if addr == "" {
		if dir, err := configDir(getenv(configDirEnv)); err == nil {
			cfg, _, err := loadConfig(dir)
			if err != nil {
				return usageError(stderr, err.Error())
			}
			if cfg.Listen != nil {
				addr = *cfg.Listen
			}
		}
	}
	if addr == "" {
		addr = defaultListen
	}
	target, err := healthTarget(addr)
	if err != nil {
		return usageError(stderr, err.Error())
	}
	if err := checkHealth(ctx, target); err != nil {
		fmt.Fprintf(stderr, "modbusly: health check failed: %v\n", err)
		return exitError
	}
	fmt.Fprintf(stdout, "modbusly is serving on http://%s/\n", target)
	return exitOK
}

// healthTarget returns the host:port at which a server listening on addr
// is reached from the same machine: an unspecified host (empty, 0.0.0.0 or
// ::) becomes the loopback address of its family. The server's Host check
// accepts the result, because it accepts the loopback names and the bound
// address.
func healthTarget(addr string) (string, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "", fmt.Errorf("invalid listen address %q: %v", addr, err)
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 || strconv.FormatUint(n, 10) != port {
		return "", fmt.Errorf("invalid listen address %q: the health check needs a port from 1 to 65535", addr)
	}
	ip := net.ParseIP(host)
	switch {
	case host == "" || ip != nil && ip.IsUnspecified() && ip.To4() != nil:
		host = "127.0.0.1"
	case ip != nil && ip.IsUnspecified():
		host = "::1"
	}
	return net.JoinHostPort(host, port), nil
}

// checkHealth sends HEAD / to target, directly (no proxy) and without
// following redirects, and reports an error unless the answer is 200 OK.
func checkHealth(ctx context.Context, target string) error {
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	url := "http://" + target + "/"
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, url, nil)
	if err != nil {
		return err
	}
	client := &http.Client{
		Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HEAD %s answered %s", url, resp.Status)
	}
	return nil
}

// splitList splits a comma-separated environment variable into its
// entries, without surrounding spaces; empty entries are skipped.
func splitList(v string) []string {
	var out []string
	for e := range strings.SplitSeq(v, ",") {
		if e = strings.TrimSpace(e); e != "" {
			out = append(out, e)
		}
	}
	return out
}

// parseFlags parses args into fs. It reports false with the exit code when
// the command must stop: after printing help, or after a usage error.
func parseFlags(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) (int, bool) {
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		printUsage(stdout)
		return exitOK, false
	}
	if err != nil {
		return usageError(stderr, err.Error()), false
	}
	return exitOK, true
}

func usageError(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "modbusly: %s\n\n", msg)
	printUsage(stderr)
	return exitUsage
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `Usage:
  modbusly [flags]                serve the web interface
  modbusly version                print version information
  modbusly healthcheck [--listen address]
                                  exit 0 if a server on this address (default
                                  as for serving) answers; for containers

Flags:
  --listen address       address and port to serve on (default %s; when
                         neither this flag, %s nor the
                         configuration file sets it and it is in use, one of
                         the next %d ports);
                         only loopback addresses unless --allow-remote is given
  --allow-remote         allow --listen on a non-loopback address; anyone who
                         can reach it and has the launch token can control
                         Modbus devices, and traffic is not encrypted
                         (see docs/security.md)
  --allowed-host name    also accept requests for this host name or address,
                         with or without :port (repeatable); needed behind a
                         reverse proxy or for names that point to this machine
  --token token          launch token, at least %d characters; default: a
                         random token printed at startup. Prefer the
                         environment variable %s, which other users cannot
                         see in the process list
  --config-dir path      directory of the configuration file config.json
                         and the device file devices.json (default: modbusly
                         in the user configuration directory, for example
                         ~/.config/modbusly)
  --no-browser           do not open the browser at startup; only print
                         the address. Never opened with --allow-remote
  -h, --help             show this help

Environment (a flag on the command line takes precedence):
  %-22s launch token, as --token
  %-22s default for --listen
  %-22s comma-separated names, accepted in addition to
                         those of --allowed-host
  %-22s default for --config-dir
  %-22s any value but 0 or false: as --no-browser

Configuration file (config.json in the --config-dir directory; flags and
environment variables take precedence):
  {"listen": "127.0.0.1:8080"}   default for --listen

Serving on the network always needs the --allow-remote flag.
`, defaultListen, listenEnv, fallbackPorts, access.MinTokenLength, tokenEnv, tokenEnv, listenEnv, allowedHostsEnv, configDirEnv, noBrowserEnv)
}

// checkListenAddr accepts host:port where port is numeric. Without
// allowRemote, host must be localhost or a loopback IP address; with it,
// host may also be empty (all interfaces) or any IP address. Host names
// other than localhost are refused either way, because the interfaces
// they resolve to are not under the user's control.
func checkListenAddr(addr string, allowRemote bool) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid --listen address %q: %v", addr, err)
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || strconv.FormatUint(n, 10) != port {
		return fmt.Errorf("invalid --listen address %q: port must be a number from 0 to 65535", addr)
	}
	if host == "localhost" {
		return nil
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.IsLoopback() {
		return nil
	}
	if !allowRemote {
		return fmt.Errorf("--listen address %q is not a loopback address; serving on the network needs --allow-remote (see docs/security.md)", addr)
	}
	if host == "" || ip != nil {
		return nil
	}
	return fmt.Errorf("invalid --listen address %q: use an IP address, localhost or an empty host for all interfaces", addr)
}

// checkBoundAddr returns the TCP address actually bound. Without
// allowRemote it must be a loopback address, because "localhost" is
// resolved by the system and could map to a non-loopback address.
func checkBoundAddr(addr net.Addr, allowRemote bool) (*net.TCPAddr, error) {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return nil, fmt.Errorf("bound to %s, which is not a TCP address", addr)
	}
	if !allowRemote && !tcp.IP.IsLoopback() {
		return nil, fmt.Errorf("bound to %s, which is not a loopback address; refusing to serve without --allow-remote", addr)
	}
	return tcp, nil
}
