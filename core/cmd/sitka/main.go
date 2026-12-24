// Command sitka is the command-line client.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"golang.org/x/term"

	"sitka/internal/client"
)

const usage = `usage:
  sitka login SERVER EMAIL    sign in; repeat to add more accounts
  sitka logout SERVER EMAIL   sign out of one account
  sitka accounts              list signed-in accounts
  sitka networks              list networks across all accounts`

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "sitka:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	store, err := client.DefaultStore()
	if err != nil {
		return err
	}
	accounts, err := store.Load()
	if err != nil {
		return err
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	defer tw.Flush()

	switch {
	case len(args) == 3 && args[0] == "login":
		password, err := readPassword()
		if err != nil {
			return err
		}
		a, err := client.Login(ctx, args[1], args[2], password)
		if err != nil {
			return err
		}
		if err := store.Put(a); err != nil {
			return err
		}
		fmt.Printf("signed in to %s as %s\n", a.Server, a.Email)

	case len(args) == 3 && args[0] == "logout":
		server, err := client.NormalizeServer(args[1])
		if err != nil {
			return err
		}
		for _, a := range accounts {
			if a.Server == server && strings.EqualFold(a.Email, args[2]) {
				if err := a.Logout(ctx); err != nil {
					fmt.Fprintln(os.Stderr, "warning: the server did not end the session:", err)
				}
				return store.Remove(a)
			}
		}
		return errors.New("no such account")

	case len(args) == 1 && args[0] == "accounts":
		fmt.Fprintln(tw, "SERVER\tEMAIL")
		for _, a := range accounts {
			fmt.Fprintf(tw, "%s\t%s\n", a.Server, a.Email)
		}

	case len(args) == 1 && args[0] == "networks":
		fmt.Fprintln(tw, "NETWORK\tCIDR\tORGANIZATION\tACCOUNT\tSERVER")
		failed := false
		for _, a := range accounts {
			networks, err := a.Networks(ctx)
			if err != nil { // one unreachable server must not hide the others
				failed = true
				fmt.Fprintf(os.Stderr, "%s (%s): %v\n", a.Server, a.Email, err)
			}
			for _, n := range networks {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", n.Name, n.CIDR, n.Organization, a.Email, a.Server)
			}
		}
		if failed {
			return errors.New("some accounts could not be queried")
		}

	default:
		return errors.New(usage)
	}
	return nil
}

func readPassword() (string, error) {
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		fmt.Fprint(os.Stderr, "Password: ")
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
