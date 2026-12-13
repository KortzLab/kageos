// Package docker manages containers, images, volumes and networks through
// the Docker Engine API on its local socket. It has its own small types,
// so the rest of KageOS does not depend on the client library's.
package docker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/distribution/reference"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// Errors.
var (
	// ErrUnavailable means the Docker Engine is not installed or not running.
	ErrUnavailable = errors.New("the Docker Engine is not running on this server")
	ErrInvalid     = errors.New("not a valid name or ID")
	ErrNotFound    = errors.New("no such object")
)

// ProjectLabel names the Compose project a container belongs to.
const ProjectLabel = "com.docker.compose.project"

// Port is a published container port.
type Port struct {
	IP      string `json:"ip"`
	Private uint16 `json:"private"`
	Public  uint16 `json:"public"`
	Type    string `json:"type"`
}

// Container is one container.
type Container struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Image   string    `json:"image"`
	State   string    `json:"state"`  // running, exited, paused and so on
	Status  string    `json:"status"` // "Up 2 hours", as Docker words it
	Created time.Time `json:"created"`
	Ports   []Port    `json:"ports"`
	// Project is the Compose project it belongs to, if any.
	Project string `json:"project"`
}

// Image is one local image.
type Image struct {
	ID      string    `json:"id"`
	Tags    []string  `json:"tags"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
	// Containers counts the containers using it; -1 if unknown.
	Containers int64 `json:"containers"`
}

// Volume is one volume.
type Volume struct {
	Name       string `json:"name"`
	Driver     string `json:"driver"`
	Mountpoint string `json:"mountpoint"`
	Project    string `json:"project"`
}

// Network is one network.
type Network struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Driver string `json:"driver"`
	Scope  string `json:"scope"`
}

// Stats are a container's resource use at one moment.
type Stats struct {
	CPUPercent float64 `json:"cpu_percent"`
	Memory     uint64  `json:"memory"`
	MemLimit   uint64  `json:"memory_limit"`
	NetRx      uint64  `json:"net_rx"`
	NetTx      uint64  `json:"net_tx"`
}

// Engine talks to the local Docker Engine. It connects on first use, so
// KageOS starts whether or not Docker is installed.
type Engine struct {
	mu sync.Mutex
	c  *client.Client
}

// New returns an Engine for the local socket, or DOCKER_HOST if set.
func New() *Engine { return &Engine{} }

func (e *Engine) client(ctx context.Context) (*client.Client, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.c == nil {
		c, err := client.New(client.FromEnv)
		if err != nil {
			return nil, err
		}
		e.c = c
	}
	if _, err := e.c.Ping(ctx, client.PingOptions{}); err != nil {
		return nil, ErrUnavailable
	}
	return e.c, nil
}

// Version returns the Engine's version, or ErrUnavailable.
func (e *Engine) Version(ctx context.Context) (string, error) {
	c, err := e.client(ctx)
	if err != nil {
		return "", err
	}
	info, err := c.Info(ctx, client.InfoOptions{})
	if err != nil {
		return "", err
	}
	return info.Info.ServerVersion, nil
}

var namePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,254}$`)

// ValidName reports whether s can be a container, volume or network name
// or ID. It never starts with a dash.
func ValidName(s string) bool { return namePattern.MatchString(s) }

// ValidImage reports whether ref is an image reference, such as
// "nginx:1.27" or "ghcr.io/owner/app@sha256:...".
func ValidImage(ref string) bool {
	if strings.HasPrefix(ref, "-") {
		return false
	}
	_, err := reference.ParseNormalizedNamed(ref)
	return err == nil
}

// Containers lists every container, running or not, by name.
func (e *Engine) Containers(ctx context.Context) ([]Container, error) {
	c, err := e.client(ctx)
	if err != nil {
		return nil, err
	}
	res, err := c.ContainerList(ctx, client.ContainerListOptions{All: true})
	if err != nil {
		return nil, err
	}
	list := make([]Container, 0, len(res.Items))
	for _, s := range res.Items {
		name := s.ID[:min(12, len(s.ID))]
		if len(s.Names) > 0 {
			name = strings.TrimPrefix(s.Names[0], "/")
		}
		ct := Container{
			ID: s.ID, Name: name, Image: s.Image, State: string(s.State), Status: s.Status,
			Created: time.Unix(s.Created, 0), Project: s.Labels[ProjectLabel], Ports: []Port{},
		}
		for _, p := range s.Ports {
			ip := ""
			if p.IP.IsValid() {
				ip = p.IP.String()
			}
			ct.Ports = append(ct.Ports, Port{IP: ip, Private: p.PrivatePort, Public: p.PublicPort, Type: p.Type})
		}
		list = append(list, ct)
	}
	slices.SortFunc(list, func(a, b Container) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

// Action is something done to a container.
type Action string

// Container actions.
const (
	Start   Action = "start"
	Stop    Action = "stop"
	Restart Action = "restart"
	Remove  Action = "remove"
)

// Destructive reports whether an action takes something away.
func (a Action) Destructive() bool { return a == Stop || a == Remove }

// Do performs an action on a container. Remove also removes a running
// container, and its anonymous volumes, but never named volumes.
func (e *Engine) Do(ctx context.Context, id string, action Action) error {
	if !ValidName(id) {
		return ErrInvalid
	}
	c, err := e.client(ctx)
	if err != nil {
		return err
	}
	switch action {
	case Start:
		_, err = c.ContainerStart(ctx, id, client.ContainerStartOptions{})
	case Stop:
		_, err = c.ContainerStop(ctx, id, client.ContainerStopOptions{})
	case Restart:
		_, err = c.ContainerRestart(ctx, id, client.ContainerRestartOptions{})
	case Remove:
		_, err = c.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	return notFound(err)
}

// Logs writes the last tail lines of a container's output to w, with
// timestamps.
func (e *Engine) Logs(ctx context.Context, id string, tail int, w io.Writer) error {
	if !ValidName(id) {
		return ErrInvalid
	}
	c, err := e.client(ctx)
	if err != nil {
		return err
	}
	inspect, err := c.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return notFound(err)
	}
	logs, err := c.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true, ShowStderr: true, Timestamps: true, Tail: fmt.Sprint(tail),
	})
	if err != nil {
		return notFound(err)
	}
	defer logs.Close() //nolint:errcheck // read-only stream
	// Without a terminal, Docker interleaves stdout and stderr in frames.
	if inspect.Container.Config != nil && inspect.Container.Config.Tty {
		_, err = io.Copy(w, logs)
	} else {
		_, err = stdcopy.StdCopy(w, w, logs)
	}
	return err
}

// Stats samples a container's resource use. Docker measures CPU over the
// second between two samples, so this takes about a second.
func (e *Engine) Stats(ctx context.Context, id string) (Stats, error) {
	if !ValidName(id) {
		return Stats{}, ErrInvalid
	}
	c, err := e.client(ctx)
	if err != nil {
		return Stats{}, err
	}
	res, err := c.ContainerStats(ctx, id, client.ContainerStatsOptions{})
	if err != nil {
		return Stats{}, notFound(err)
	}
	defer res.Body.Close() //nolint:errcheck // read-only stream
	var s container.StatsResponse
	if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
		return Stats{}, err
	}
	out := Stats{Memory: s.MemoryStats.Usage, MemLimit: s.MemoryStats.Limit}
	// Page cache is reclaimable; docker stats leaves it out too.
	if cache := s.MemoryStats.Stats["inactive_file"]; cache < out.Memory {
		out.Memory -= cache
	}
	cpu := float64(s.CPUStats.CPUUsage.TotalUsage) - float64(s.PreCPUStats.CPUUsage.TotalUsage)
	system := float64(s.CPUStats.SystemUsage) - float64(s.PreCPUStats.SystemUsage)
	if cpu > 0 && system > 0 {
		out.CPUPercent = cpu / system * float64(max(s.CPUStats.OnlineCPUs, 1)) * 100
	}
	for _, n := range s.Networks {
		out.NetRx += n.RxBytes
		out.NetTx += n.TxBytes
	}
	return out, nil
}

// Images lists local images, newest first.
func (e *Engine) Images(ctx context.Context) ([]Image, error) {
	c, err := e.client(ctx)
	if err != nil {
		return nil, err
	}
	res, err := c.ImageList(ctx, client.ImageListOptions{})
	if err != nil {
		return nil, err
	}
	list := make([]Image, 0, len(res.Items))
	for _, s := range res.Items {
		tags := s.RepoTags
		if tags == nil {
			tags = []string{}
		}
		list = append(list, Image{ID: s.ID, Tags: tags, Size: s.Size, Created: time.Unix(s.Created, 0), Containers: s.Containers})
	}
	slices.SortFunc(list, func(a, b Image) int { return b.Created.Compare(a.Created) })
	return list, nil
}

// Pull downloads an image, writing progress lines to out.
func (e *Engine) Pull(ctx context.Context, ref string, out io.Writer) error {
	if !ValidImage(ref) {
		return ErrInvalid
	}
	c, err := e.client(ctx)
	if err != nil {
		return err
	}
	res, err := c.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err != nil {
		return err
	}
	defer res.Close() //nolint:errcheck // read to the end below
	last := map[string]string{}
	for msg, err := range res.JSONMessages(ctx) {
		if err != nil {
			return err
		}
		if msg.Error != nil {
			return errors.New(msg.Error.Message)
		}
		// Layers report progress many times a second; print each step once.
		line := strings.TrimSpace(msg.ID + " " + msg.Status)
		if msg.ID != "" && last[msg.ID] == msg.Status {
			continue
		}
		last[msg.ID] = msg.Status
		_, _ = fmt.Fprintln(out, line)
	}
	return nil
}

// RemoveImage removes an image. It fails while a container uses it.
func (e *Engine) RemoveImage(ctx context.Context, id string) error {
	if !ValidName(strings.TrimPrefix(id, "sha256:")) && !ValidImage(id) {
		return ErrInvalid
	}
	c, err := e.client(ctx)
	if err != nil {
		return err
	}
	_, err = c.ImageRemove(ctx, id, client.ImageRemoveOptions{PruneChildren: true})
	return notFound(err)
}

// PruneImages removes images no container uses and no tag names, and
// returns the space freed.
func (e *Engine) PruneImages(ctx context.Context) (uint64, error) {
	c, err := e.client(ctx)
	if err != nil {
		return 0, err
	}
	res, err := c.ImagePrune(ctx, client.ImagePruneOptions{})
	if err != nil {
		return 0, err
	}
	return res.Report.SpaceReclaimed, nil
}

// Volumes lists volumes by name.
func (e *Engine) Volumes(ctx context.Context) ([]Volume, error) {
	c, err := e.client(ctx)
	if err != nil {
		return nil, err
	}
	res, err := c.VolumeList(ctx, client.VolumeListOptions{})
	if err != nil {
		return nil, err
	}
	list := make([]Volume, 0, len(res.Items))
	for _, v := range res.Items {
		list = append(list, Volume{Name: v.Name, Driver: v.Driver, Mountpoint: v.Mountpoint, Project: v.Labels[ProjectLabel]})
	}
	slices.SortFunc(list, func(a, b Volume) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

// RemoveVolume deletes a volume and its data. It fails while a container
// uses it.
func (e *Engine) RemoveVolume(ctx context.Context, name string) error {
	if !ValidName(name) {
		return ErrInvalid
	}
	c, err := e.client(ctx)
	if err != nil {
		return err
	}
	_, err = c.VolumeRemove(ctx, name, client.VolumeRemoveOptions{})
	return notFound(err)
}

// Networks lists networks by name.
func (e *Engine) Networks(ctx context.Context) ([]Network, error) {
	c, err := e.client(ctx)
	if err != nil {
		return nil, err
	}
	res, err := c.NetworkList(ctx, client.NetworkListOptions{})
	if err != nil {
		return nil, err
	}
	list := make([]Network, 0, len(res.Items))
	for _, n := range res.Items {
		list = append(list, Network{ID: n.ID, Name: n.Name, Driver: n.Driver, Scope: n.Scope})
	}
	slices.SortFunc(list, func(a, b Network) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

// RemoveNetwork removes a network. Docker's own networks cannot be removed.
func (e *Engine) RemoveNetwork(ctx context.Context, id string) error {
	if !ValidName(id) || slices.Contains([]string{"bridge", "host", "none"}, id) {
		return ErrInvalid
	}
	c, err := e.client(ctx)
	if err != nil {
		return err
	}
	_, err = c.NetworkRemove(ctx, id, client.NetworkRemoveOptions{})
	return notFound(err)
}

func notFound(err error) error {
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "no such") {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}
