package app

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"t10-deploy/internal/config"
)

// Lifecycle is down, status and logs: they act on the deployment the config
// renders, on either target, so nobody types the Compose file's path or the
// namespace. They run docker or kubectl on the host and read no release, so
// they work with the network down.
type Lifecycle struct {
	Options
	Stdout, Stderr io.Writer
	// Volumes: down also deletes the data (compose volumes, cluster manifests).
	Volumes bool
	// Follow and Service are logs' flags.
	Follow  bool
	Service string
}

func (l Lifecycle) load() (*config.Config, string, error) {
	c, err := config.Load(l.Config)
	if err != nil {
		return nil, "", err
	}
	out, err := outDir(c, l.Options)
	if err != nil {
		return nil, "", err
	}
	return c, out, nil
}

func (l Lifecycle) run(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr, cmd.Stdin = l.Stdout, l.Stderr, os.Stdin
	return cmd.Run()
}

// composeFile is the rendered Compose file, which must exist.
func (l Lifecycle) composeFile(c *config.Config, out string) (string, error) {
	file := l.File
	if file == "" {
		file = "compose.yml"
	}
	path := filepath.Join(out, file)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("nothing rendered at %s: run `t10-deploy render` or `up` first", path)
	}
	return path, nil
}

// Down stops the deployment. It deletes data only with Volumes.
func (l Lifecycle) Down() error {
	c, out, err := l.load()
	if err != nil {
		return err
	}
	if c.Target == "compose" {
		path, err := l.composeFile(c, out)
		if err != nil {
			return err
		}
		args := []string{"compose", "-f", path, "down"}
		if l.Volumes {
			args = append(args, "-v")
		}
		return l.run("docker", args...)
	}
	if !l.Volumes {
		// Stop the workloads and keep everything else, including volumes.
		return l.run("kubectl", "-n", c.Namespace, "scale", "deployment,statefulset", "--all", "--replicas=0")
	}
	return l.run("sh", "-c", "kubectl kustomize --load-restrictor LoadRestrictionsNone '"+out+"' | kubectl delete -f - --ignore-not-found")
}

// Status shows what is running.
func (l Lifecycle) Status() error {
	c, out, err := l.load()
	if err != nil {
		return err
	}
	if c.Target == "compose" {
		path, err := l.composeFile(c, out)
		if err != nil {
			return err
		}
		return l.run("docker", "compose", "-f", path, "ps")
	}
	return l.run("kubectl", "-n", c.Namespace, "get", "pods")
}

// Logs shows a service's logs, or all of them.
func (l Lifecycle) Logs() error {
	c, out, err := l.load()
	if err != nil {
		return err
	}
	if c.Target == "compose" {
		path, err := l.composeFile(c, out)
		if err != nil {
			return err
		}
		args := []string{"compose", "-f", path, "logs", "--tail", "200"}
		if l.Follow {
			args = append(args, "-f")
		}
		if l.Service != "" {
			args = append(args, l.Service)
		}
		return l.run("docker", args...)
	}
	args := []string{"-n", c.Namespace, "logs", "--tail=200"}
	if l.Follow {
		args = append(args, "-f")
	}
	if l.Service == "" {
		return fmt.Errorf("logs on a cluster needs a service name")
	}
	args = append(args, "-l", "app.kubernetes.io/name="+l.Service)
	return l.run("kubectl", args...)
}
