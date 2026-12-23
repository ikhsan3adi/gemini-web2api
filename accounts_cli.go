package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/ikhsan3adi/gemini-web2api/internal/accounts"
	"github.com/ikhsan3adi/gemini-web2api/internal/config"
)

func defaultAccountsStorePath(configPath, stateDir string) string {
	if configPath != "" {
		return filepath.Join(filepath.Dir(configPath), "accounts.json")
	}
	if stateDir != "" {
		return filepath.Join(stateDir, "accounts.json")
	}
	return "accounts.json"
}

func loadPoolForCLI(configPath, accountsPath string) (*accounts.Pool, string, error) {
	if configPath == "" {
		configPath = os.Getenv("GEMINI_WEB2API_CONFIG")
	}
	if configPath == "" {
		configPath = config.Find()
	}
	cfg, err := config.Load(configPath)
	if err != nil && configPath != "" {
		return nil, "", fmt.Errorf("load config %s: %w", configPath, err)
	}
	storePath := strings.TrimSpace(accountsPath)
	if storePath == "" {
		storePath = strings.TrimSpace(cfg.AccountsFile)
	}
	if storePath == "" {
		storePath = config.FindAccounts()
	}
	if storePath == "" {
		storePath = defaultAccountsStorePath(configPath, defaultStateDir())
	}
	cfg.AccountsFile = storePath
	pool, err := accounts.NewPool(cfg, storePath, nil)
	if err != nil {
		return nil, storePath, err
	}
	return pool, storePath, nil
}

func printAccountsUsage() {
	fmt.Println(`Usage: gemini-web2api accounts <command> [options]

Commands:
  list                                 List configured accounts
  add --label NAME [options]           Add a new account (--cookie-file, --cookie, or --stdin)
  import <file-or-dir> [options]       Import one cookie JSON file or a directory of *.json files
  enable <id-or-label>                 Enable an account
  disable <id-or-label>                Disable an account
  remove <id-or-label>                 Remove a stored account
  test [id-or-label]                   Test one or all enabled accounts against Gemini

Common options:
  --config <path>                      Config file path
  --accounts-file <path>               Accounts store JSON path`)
}

func runAccountsCLI(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printAccountsUsage()
		return nil
	}

	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list", "ls":
		fs := flag.NewFlagSet("accounts list", flag.ContinueOnError)
		cfgPath := fs.String("config", "", "Config file path")
		accPath := fs.String("accounts-file", "", "Accounts store path")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		pool, storePath, err := loadPoolForCLI(*cfgPath, *accPath)
		if err != nil {
			return err
		}
		views := pool.List()
		if len(views) == 0 {
			fmt.Printf("No accounts configured (store: %s)\n", storePath)
			return nil
		}
		tw := tabwriter.NewWriter(os.Stdout, 0, 2, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "ID\tLABEL\tSTATUS\tSOURCE\tAUTH_USER\tPROXY\tCOOKIES")
		for _, v := range views {
			proxy := v.Proxy
			if proxy == "" {
				proxy = "-"
			}
			au := v.AuthUser
			if au == "" {
				au = "-"
			}
			cookies := v.CookiePreview
			if cookies == "" {
				cookies = "none"
			}
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				v.ID, v.Label, v.Status, v.Source, au, proxy, cookies)
		}
		return tw.Flush()

	case "add":
		fs := flag.NewFlagSet("accounts add", flag.ContinueOnError)
		cfgPath := fs.String("config", "", "Config file path")
		accPath := fs.String("accounts-file", "", "Accounts store path")
		label := fs.String("label", "", "Account label (required)")
		cookieFile := fs.String("cookie-file", "", "Path to cookie file to read or reference")
		cookieInline := fs.String("cookie", "", "Raw cookie header or JSON string")
		fromStdin := fs.Bool("stdin", false, "Read cookie content from stdin")
		keepFileRef := fs.Bool("keep-file-ref", false, "Reference --cookie-file by path instead of copying contents into accounts.json")
		authUser := fs.String("auth-user", "", "Google auth_user index (e.g. 0, 1)")
		proxy := fs.String("proxy", "", "Per-account proxy URL")
		note := fs.String("note", "", "Optional note")
		if err := fs.Parse(rest); err != nil {
			return err
		}

		rawCookie := strings.TrimSpace(*cookieInline)
		refFile := ""
		switch {
		case *fromStdin:
			b, err := io.ReadAll(os.Stdin)
			if err != nil {
				return fmt.Errorf("read cookie from stdin: %w", err)
			}
			rawCookie = strings.TrimSpace(string(b))
		case *cookieFile != "":
			if *keepFileRef {
				refFile = *cookieFile
			} else {
				b, err := os.ReadFile(*cookieFile)
				if err != nil {
					return fmt.Errorf("read cookie file %s: %w", *cookieFile, err)
				}
				rawCookie = strings.TrimSpace(string(b))
			}
		}

		pool, storePath, err := loadPoolForCLI(*cfgPath, *accPath)
		if err != nil {
			return err
		}
		enabled := true
		view, err := pool.Add(accounts.AccountInput{
			Label:      *label,
			Cookie:     rawCookie,
			CookieFile: refFile,
			AuthUser:   *authUser,
			Proxy:      *proxy,
			Enabled:    &enabled,
			Note:       *note,
		})
		if err != nil {
			return err
		}
		fmt.Printf("Added account %s (%s) to %s [%s]\n", view.Label, view.ID, storePath, view.CookiePreview)
		return nil

	case "import":
		fs := flag.NewFlagSet("accounts import", flag.ContinueOnError)
		cfgPath := fs.String("config", "", "Config file path")
		accPath := fs.String("accounts-file", "", "Accounts store path")
		proxy := fs.String("proxy", "", "Optional proxy URL applied to imported accounts")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("usage: gemini-web2api accounts import <file-or-dir>")
		}
		pool, storePath, err := loadPoolForCLI(*cfgPath, *accPath)
		if err != nil {
			return err
		}
		added, skipped, err := pool.ImportPath(fs.Arg(0), *proxy)
		if err != nil {
			return err
		}
		fmt.Printf("Imported %d account(s) into %s\n", len(added), storePath)
		for _, v := range added {
			fmt.Printf("  + %s (%s) [%s]\n", v.Label, v.ID, v.CookiePreview)
		}
		for _, s := range skipped {
			fmt.Printf("  ! skipped %s\n", s)
		}
		return nil

	case "enable", "disable":
		fs := flag.NewFlagSet("accounts "+sub, flag.ContinueOnError)
		cfgPath := fs.String("config", "", "Config file path")
		accPath := fs.String("accounts-file", "", "Accounts store path")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return fmt.Errorf("usage: gemini-web2api accounts %s <id-or-label>", sub)
		}
		pool, _, err := loadPoolForCLI(*cfgPath, *accPath)
		if err != nil {
			return err
		}
		acc, ok := pool.FindByIDOrLabel(fs.Arg(0))
		if !ok {
			return fmt.Errorf("account %q not found", fs.Arg(0))
		}
		en := sub == "enable"
		view, err := pool.Update(acc.Record.ID, accounts.AccountPatch{Enabled: &en})
		if err != nil {
			return err
		}
		fmt.Printf("Account %s (%s) enabled=%t\n", view.Label, view.ID, view.Enabled)
		return nil

	case "remove", "rm", "delete":
		fs := flag.NewFlagSet("accounts remove", flag.ContinueOnError)
		cfgPath := fs.String("config", "", "Config file path")
		accPath := fs.String("accounts-file", "", "Accounts store path")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		if fs.NArg() < 1 {
			return errors.New("usage: gemini-web2api accounts remove <id-or-label>")
		}
		pool, _, err := loadPoolForCLI(*cfgPath, *accPath)
		if err != nil {
			return err
		}
		acc, ok := pool.FindByIDOrLabel(fs.Arg(0))
		if !ok {
			return fmt.Errorf("account %q not found", fs.Arg(0))
		}
		if err := pool.Delete(acc.Record.ID); err != nil {
			return err
		}
		fmt.Printf("Removed account %s (%s)\n", acc.Record.Label, acc.Record.ID)
		return nil

	case "test":
		fs := flag.NewFlagSet("accounts test", flag.ContinueOnError)
		cfgPath := fs.String("config", "", "Config file path")
		accPath := fs.String("accounts-file", "", "Accounts store path")
		if err := fs.Parse(rest); err != nil {
			return err
		}
		pool, _, err := loadPoolForCLI(*cfgPath, *accPath)
		if err != nil {
			return err
		}
		var ids []string
		if fs.NArg() >= 1 {
			acc, ok := pool.FindByIDOrLabel(fs.Arg(0))
			if !ok {
				return fmt.Errorf("account %q not found", fs.Arg(0))
			}
			ids = []string{acc.Record.ID}
		} else {
			for _, v := range pool.List() {
				if v.Enabled {
					ids = append(ids, v.ID)
				}
			}
		}
		if len(ids) == 0 {
			return errors.New("no enabled accounts to test")
		}
		allOK := true
		for _, id := range ids {
			res, err := pool.Test(id)
			if err != nil {
				fmt.Printf("FAIL %s: %v\n", id, err)
				allOK = false
				continue
			}
			if res.OK {
				fmt.Printf("OK   %s (%s) %dms xsrf=%t models=%d\n",
					res.Account.Label, res.Account.ID, res.LatencyMS, res.HasXSRF, len(res.DiscoveredModels))
			} else {
				fmt.Printf("FAIL %s (%s) %dms error=%s\n",
					res.Account.Label, res.Account.ID, res.LatencyMS, res.Error)
				allOK = false
			}
		}
		if !allOK {
			return errors.New("one or more account checks failed")
		}
		return nil

	default:
		printAccountsUsage()
		return fmt.Errorf("unknown accounts subcommand %q", sub)
	}
}
