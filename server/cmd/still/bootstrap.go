package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/term"

	"still/internal/auth"
)

func runBootstrap(ctx context.Context, pool *pgxpool.Pool, in *os.File, out io.Writer, pipe bool) error {
	fd := int(in.Fd())
	if term.IsTerminal(fd) == pipe {
		return errors.New("use bootstrap on a terminal or bootstrap --stdin with piped input")
	}
	reader := bufio.NewReader(in)
	var fields [4]string
	for i, prompt := range []string{"Workspace name", "Administrator name", "Email", "Password"} {
		if !pipe {
			fmt.Fprintf(out, "%s: ", prompt)
		}
		if !pipe && i == 3 {
			password, err := term.ReadPassword(fd)
			fmt.Fprintln(out)
			if err != nil {
				return errors.New("could not read password")
			}
			fields[i] = string(password)
			clear(password)
			break
		}
		line, partial, err := reader.ReadLine()
		if err != nil || partial {
			return errors.New("expected four lines: workspace, administrator, email, password")
		}
		fields[i] = string(line)
	}
	if err := auth.Bootstrap(ctx, pool, fields[0], fields[1], fields[2], fields[3]); err != nil {
		return err
	}
	fmt.Fprintln(out, "Administrator created.")
	return nil
}
