package ai

import (
	"context"
	"fmt"
	"github.com/sasin91/penny/platform"
	"io"
	"os"
	"os/exec"
	"strings"
)

type Cmd struct {
	binary  string
	args    []string
	env     map[string]string
	workDir string
	stdin   string
}

type Process struct {
	Stdout io.ReadCloser
	cmd    *exec.Cmd
}

func (p *Process) Wait() error {
	return p.cmd.Wait()
}

func Spawn(binary string, args ...string) *Cmd {
	return &Cmd{binary: binary, args: args}
}

func (c *Cmd) Stdin(s string) *Cmd {
	c.stdin = s
	return c
}

func (c *Cmd) Env(env map[string]string) *Cmd {
	c.env = env
	return c
}

func (c *Cmd) WorkDir(dir string) *Cmd {
	c.workDir = dir
	return c
}

func (c *Cmd) Start(ctx context.Context) (*Process, error) {
	path, ok := platform.ResolveExecutable(c.binary)
	if !ok {
		return nil, fmt.Errorf("%s not installed or not in PATH", c.binary)
	}

	cmd := exec.CommandContext(ctx, path, c.args...)
	if c.env != nil {
		cmd.Env = os.Environ()
		for key, value := range c.env {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	if c.workDir != "" {
		cmd.Dir = c.workDir
	}

	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if c.stdin != "" {
		cmd.Stdin = strings.NewReader(c.stdin)
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		_, _ = io.Copy(os.Stderr, stderr)
	}()
	return &Process{Stdout: stdout, cmd: cmd}, nil
}
