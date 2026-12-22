package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"
	"time"
)

type optionKey struct{ command, name string }

// Only documented clearing operations may accept an explicit empty string.
// wacrawl currently has none.
var allowEmpty = map[optionKey]bool{}

type command struct {
	*flag.FlagSet
	children      map[string]*command
	run           func() error
	subcommandErr error
	query         *string
	variadic      bool
}

func newCommand(name string, run func() error) *command {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return &command{FlagSet: fs, children: make(map[string]*command), run: run}
}

func (c *command) add(name string, run func() error) *command {
	child := newCommand(strings.TrimSpace(c.Name()+" "+name), run)
	c.children[name] = child
	return child
}

func (a *app) globalFlags() *command {
	root := newCommand("", nil)
	root.BoolVar(&a.json, "json", false, "")
	root.StringVar(&a.dbPath, "db", defaultDBPath(), "")
	root.StringVar(&a.source, "source", "", "")
	root.StringVar(&a.syncFlag, "sync", string(archiveSyncAuto), "")
	root.DurationVar(&a.syncMaxAge, "sync-max-age", 15*time.Minute, "")
	root.BoolVar(&a.version, "version", false, "")
	return root
}

func isBool(f *flag.Flag) bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// Consume one option using the registered flag's arity, including after a
// search query. Never consume a following option as a separate value.
func (c *command) option(arg string, rest []string, help bool) ([]string, error) {
	name, value, inline := strings.Cut(strings.TrimPrefix(arg[1:], "-"), "=")
	f := c.Lookup(name)
	if f == nil {
		return rest, fmt.Errorf("unknown option %q (put dash-prefixed arguments after --)", arg)
	}
	if !inline {
		switch {
		case isBool(f):
			value = "true"
		case len(rest) == 0 || strings.HasPrefix(rest[0], "-"):
			return rest, fmt.Errorf("--%s needs a value (use --%s=value for a leading dash, or -- before positional arguments)", name, name)
		default:
			value, rest = rest[0], rest[1:]
		}
	}
	if help {
		return rest, nil
	}
	if strings.TrimSpace(value) == "" && (value != "" || !allowEmpty[optionKey{c.Name(), name}]) {
		return rest, fmt.Errorf("--%s needs a value (omit the option only if you want the default)", name)
	}
	if err := c.Set(name, value); err != nil {
		return rest, fmt.Errorf("invalid value for --%s: %w", name, err)
	}
	return rest, nil
}

func (c *command) parse(args []string) (*command, bool, error) {
	// Help outranks even an earlier malformed option. Walk the same tree to
	// find its topic, without dispatching a command.
	help := commandWantsHelp(args)
	literal := false
	var words []string
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		if help && (arg == "--" || c.run != nil) {
			break
		}
		if !literal && arg == "--" {
			literal = true
			continue
		}
		if !literal && strings.HasPrefix(arg, "-") {
			var err error
			args, err = c.option(arg, args, help)
			if err != nil && !help {
				return nil, false, err
			}
			continue
		}
		if strings.TrimSpace(arg) == "" && !help {
			return nil, false, fmt.Errorf("%s needs a non-blank argument", strings.TrimSpace("wacrawl "+c.Name()))
		}
		if c.run != nil {
			words = append(words, arg)
			continue
		}
		if arg == "help" && !literal && !help {
			return c.helpTopic(args)
		}
		if child := c.children[arg]; child != nil {
			c = child
		} else if !help {
			if c.subcommandErr != nil {
				return nil, false, c.subcommandErr
			}
			return nil, false, fmt.Errorf("unknown command %q", strings.TrimSpace(c.Name()+" "+arg))
		}
	}
	if help {
		return c, true, nil
	}
	switch {
	case c.subcommandErr != nil:
		return nil, false, c.subcommandErr
	case c.query != nil:
		if len(words) == 0 || (!c.variadic && len(words) > 1) {
			return nil, false, fmt.Errorf("%s requires exactly one query", c.Name())
		}
		*c.query = strings.Join(words, " ")
	case len(words) > 0:
		return nil, false, fmt.Errorf("%s takes flags only", c.Name())
	}
	return c, false, nil
}
