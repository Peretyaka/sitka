// Command sitka controls the local sitkad daemon.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"

	"golang.org/x/term"

	"sitka/internal/client"
	"sitka/internal/daemon"
)

const usage = `usage:
  sitka login SERVER            sign in with a browser; repeat to add more accounts
  sitka login SERVER EMAIL      sign in with a password
  sitka enroll SERVER           connect a server with an enrollment key
  sitka logout SERVER EMAIL     sign out of one account
  sitka accounts                list signed-in accounts
  sitka networks                list networks across all accounts
  sitka up NETWORK [EMAIL]      connect to a network; others stay connected
  sitka down NETWORK [EMAIL]    disconnect from a network
  sitka share NETWORK SUBNET    let a network use a subnet next to this device
  sitka unshare NETWORK SUBNET  stop that; SUBNET may also be the word internet,
                                or a site such as crm.example.com
  sitka use NETWORK SITE        open a site through the device that the network offers
  sitka unuse NETWORK SITE      open it directly again; SITE may be the word all
  sitka exit NETWORK DEVICE     send internet traffic through a device
  sitka exit off                send it directly again
  sitka trust NETWORK           open sites of its organization in .sitka over HTTPS
                                without warnings
  sitka trust                   list such organizations, and add them to the browsers
                                of this user
  sitka untrust NETWORK         stop that
  sitka certificate NETWORK DIRECTORY
                                write sitka.crt and sitka.key for a web server here
  sitka status                  show connected networks and peers

NETWORK is a name, organization/name, server/organization/name, or id.`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "sitka:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	socket := os.Getenv("SITKA_SOCKET")
	if socket == "" {
		socket = daemon.DefaultSocket
	}
	call := func(in daemon.Request, out any) error { return daemon.Call(ctx, socket, args[0], in, out) }
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	defer tw.Flush()

	switch n := len(args) - 1; {
	case args[0] == "login" && n == 1:
		var s client.SignIn
		if err := daemon.Call(ctx, socket, "signin", daemon.Request{Server: args[1]}, &s); err != nil {
			return err
		}
		fmt.Printf("Open this address in a browser on any device:\n\n  %s\n\nThe page must show the code %s.\n", s.URL, s.Code)
		var a client.Account
		if err := daemon.Call(ctx, socket, "signin-wait", daemon.Request{Server: s.Server, Secret: s.Secret}, &a); err != nil {
			return err
		}
		fmt.Printf("signed in to %s as %s\n", a.Server, a.Email)
	case args[0] == "login" && n == 2:
		password, err := readSecret("Password: ")
		if err != nil {
			return err
		}
		var a client.Account
		if err := call(daemon.Request{Server: args[1], Email: args[2], Password: password}, &a); err != nil {
			return err
		}
		fmt.Printf("signed in to %s as %s\n", a.Server, a.Email)
	case args[0] == "enroll" && n == 1:
		key, err := readSecret("Enrollment key: ")
		if err != nil {
			return err
		}
		var a client.Account
		if err := call(daemon.Request{Server: args[1], Secret: key}, &a); err != nil {
			return err
		}
		fmt.Printf("added %s, now run: sitka up NETWORK\n", a.Email)
	case args[0] == "logout" && n == 2:
		if err := call(daemon.Request{Server: args[1], Email: args[2]}, nil); err != nil {
			return err
		}
		_, err := browsers(ctx, socket)
		return err
	case args[0] == "trust" && n == 0:
		trusted, err := browsers(ctx, socket)
		for _, a := range trusted {
			fmt.Fprintf(tw, "%s\t%s\n", a.Organization, a.Server)
		}
		return err
	case (args[0] == "trust" || args[0] == "untrust") && n == 1:
		if err := call(daemon.Request{Network: args[1]}, nil); err != nil {
			return err
		}
		if _, err := browsers(ctx, socket); err != nil {
			return err
		}
		fmt.Println("done; browsers that are open notice it after a restart")
	case args[0] == "certificate" && n == 2:
		var f daemon.SiteFiles
		if err := call(daemon.Request{Network: args[1]}, &f); err != nil {
			return err
		}
		names, saved, err := saveCertificate(args[2], f)
		if err != nil {
			return err
		}
		state := "unchanged"
		if saved {
			state = "saved"
		}
		fmt.Printf("%s: %s\n", state, strings.Join(names, ", "))
	case args[0] == "accounts" && n == 0:
		var accounts []client.Account
		if err := call(daemon.Request{}, &accounts); err != nil {
			return err
		}
		fmt.Fprintln(tw, "SERVER\tEMAIL")
		for _, a := range accounts {
			fmt.Fprintf(tw, "%s\t%s\n", a.Server, a.Email)
		}
	case args[0] == "networks" && n == 0:
		var list daemon.NetworkList
		if err := call(daemon.Request{}, &list); err != nil {
			return err
		}
		fmt.Fprintln(tw, "NETWORK\tCIDR\tUP\tACCOUNT\tSERVER")
		for _, n := range list.Networks {
			up := "-"
			if n.Up {
				up = "yes"
			}
			fmt.Fprintf(tw, "%s/%s\t%s\t%s\t%s\t%s\n", n.Organization, n.Name, n.CIDR, up, n.Email, n.Server)
		}
		if len(list.Problems) > 0 {
			return errors.New(strings.Join(list.Problems, "\n"))
		}
	case args[0] == "up" && (n == 1 || n == 2):
		var s daemon.Status
		if err := call(daemon.Request{Network: args[1], Email: strings.Join(args[2:], "")}, &s); err != nil {
			return err
		}
		fmt.Printf("%s is up, address %s%s\n", s.Network, s.IP, remapped(s))
	case args[0] == "down" && (n == 1 || n == 2):
		return call(daemon.Request{Network: args[1], Email: strings.Join(args[2:], "")}, nil)
	case (args[0] == "share" || args[0] == "unshare") && n == 2:
		return call(daemon.Request{Network: args[1], Subnet: args[2]}, nil)
	case (args[0] == "use" || args[0] == "unuse") && n == 2:
		return call(daemon.Request{Network: args[1], Site: args[2]}, nil)
	case args[0] == "exit" && n == 1 && args[1] == "off":
		return call(daemon.Request{}, nil)
	case args[0] == "exit" && n == 2:
		return call(daemon.Request{Network: args[1], Device: args[2]}, nil)
	case args[0] == "status" && n == 0:
		var all []daemon.Status
		if err := call(daemon.Request{}, &all); err != nil {
			return err
		}
		for _, s := range all {
			if s.IP.IsValid() {
				fmt.Fprintf(tw, "%s  %s  %s  %s%s\n", s.Network, s.IP, s.Email, s.Server, remapped(s))
			} else {
				fmt.Fprintf(tw, "%s  not connected  %s  %s\n", s.Network, s.Email, s.Server)
			}
			if s.Error != "" {
				fmt.Fprintf(tw, "  problem: %s\n", s.Error)
			}
			if s.Domain != "" && s.DNS {
				fmt.Fprintf(tw, "  names end with .%s\n", s.Domain)
			} else if s.Domain != "" {
				fmt.Fprintf(tw, "  names end with .%s, but this system needs systemd-resolved to use them\n", s.Domain)
			}
			if s.Closed && len(s.Peers) == 0 {
				fmt.Fprintln(tw, "  no rule gives access to devices here yet: ask the administrator")
			}
			for _, p := range s.Peers {
				state := "offline"
				switch {
				case p.Via != "":
					state = "behind " + p.Via
					if !p.Connected {
						state += ", which is not connected"
					}
				case p.Connected && p.Path == "relay":
					state = "connected through relay"
				case p.Connected:
					state = "connected directly to " + p.Path
				case p.Online:
					state = "connecting"
				}
				fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", p.IP, p.Name, p.User, state)
			}
			switch {
			case s.Exit != "" && s.ExitReady:
				fmt.Fprintf(tw, "  internet traffic goes through %s\n", s.Exit)
			case s.Exit != "":
				fmt.Fprintf(tw, "  internet traffic is blocked: %s is not connected; to go online directly, run: sitka exit off\n", s.Exit)
			case len(s.Exits) > 0:
				fmt.Fprintf(tw, "  internet access is possible through %s\n", strings.Join(s.Exits, ", "))
			}
			for _, r := range s.Routes {
				as := ""
				if r.Local != r.Real {
					as = fmt.Sprintf(", shown as %s because of an address conflict", r.Local)
				}
				fmt.Fprintf(tw, "  %s through %s%s\n", r.Real, r.Via, as)
			}
			for _, site := range s.Sites {
				switch {
				case !site.Used:
					fmt.Fprintf(tw, "  %s can open through %s: sitka use %s %s\n", site.Domain, site.Via, s.Network, site.Domain)
				case site.Ready:
					fmt.Fprintf(tw, "  %s opens through %s\n", site.Domain, site.Via)
				default:
					fmt.Fprintf(tw, "  %s does not open: %s is not connected; to open it directly, run: sitka unuse %s %s\n", site.Domain, site.Via, s.Network, site.Domain)
				}
			}
			for _, d := range s.Domains {
				if d.Used {
					fmt.Fprintf(tw, "  this network answers for %s\n", strings.Join(d.Names, ", "))
				} else {
					fmt.Fprintf(tw, "  this network has names in %s: sitka use %s %s\n", d.Domain, s.Network, d.Domain)
				}
			}
			for _, d := range s.SharedSites {
				fmt.Fprintf(tw, "  this device leads to %s\n", d)
			}
			for _, d := range s.OfferedSites {
				fmt.Fprintf(tw, "  %s is allowed here, but the administrator has not added it in the panel\n", d)
			}
			for _, p := range s.Shared {
				fmt.Fprintf(tw, "  this device shares %s\n", subnet(p))
			}
			for _, p := range s.Offered {
				fmt.Fprintf(tw, "  %s is allowed here, but the administrator has not allowed it in the panel\n", subnet(p))
			}
		}
	default:
		return errors.New(usage)
	}
	return nil
}

// browsers gives browsers of this user the same authorities as the system has.
func browsers(ctx context.Context, socket string) (trusted []daemon.Authority, err error) {
	if err := daemon.Call(ctx, socket, "authorities", daemon.Request{}, &trusted); err != nil {
		return nil, err
	}
	return trusted, syncBrowsers(trusted)
}

// subnet names what a device shares.
func subnet(p netip.Prefix) string {
	if p.Bits() == 0 {
		return "internet access"
	}
	return p.String()
}

func remapped(s daemon.Status) string {
	if s.Local == s.Real {
		return ""
	}
	return fmt.Sprintf("  (%s is shown as %s because of an address conflict)", s.Real, s.Local)
}

func readSecret(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		fmt.Fprint(os.Stderr, prompt)
		b, err := term.ReadPassword(fd)
		fmt.Fprintln(os.Stderr)
		return string(b), err
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if line != "" {
		err = nil
	}
	return strings.TrimRight(line, "\r\n"), err
}
