package main

// Docker: список контейнеров с CPU/памятью/сетью, управление (start/stop/restart/pause/kill/remove),
// логи, inspect, exec, образы. Работаем напрямую с Docker Engine API через /var/run/docker.sock.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type Docker struct {
	sock   string
	client *http.Client

	mu      sync.Mutex
	pidAt   map[string]cachedPid
	netPrev map[string]netPrev
}

type cachedPid struct {
	pid int
	at  time.Time
}

type netPrev struct {
	rx, tx uint64
	at     time.Time
}

func NewDocker() *Docker {
	sock := "/var/run/docker.sock"
	if h := os.Getenv("DOCKER_HOST"); strings.HasPrefix(h, "unix://") {
		sock = strings.TrimPrefix(h, "unix://")
	}
	return &Docker{
		sock: sock,
		client: &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sock)
			},
			MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second,
		}},
		pidAt: map[string]cachedPid{}, netPrev: map[string]netPrev{},
	}
}

func (d *Docker) Available() bool {
	_, err := os.Stat(d.sock)
	return err == nil
}

func (d *Docker) req(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	r, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(r)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		var e struct{ Message string }
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if json.Unmarshal(b, &e) == nil && e.Message != "" {
			return nil, errors.New(e.Message)
		}
		return nil, fmt.Errorf("docker: HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return resp, nil
}

func (d *Docker) getJSON(ctx context.Context, path string, v any) error {
	resp, err := d.req(ctx, "GET", path, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(resp.Body).Decode(v)
}

// ---------- список ----------

type dockerPort struct {
	IP          string
	PrivatePort int
	PublicPort  int
	Type        string
}

type Container struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Image    string            `json:"image"`
	State    string            `json:"state"`
	Status   string            `json:"status"`
	Created  int64             `json:"created"`
	Ports    []string          `json:"ports"`
	Project  string            `json:"project,omitempty"`
	Service  string            `json:"service,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	CPU      float64           `json:"cpu"`
	Mem      uint64            `json:"mem"`
	MemLimit uint64            `json:"memLimit"`
	Procs    int               `json:"procs"`
	RxRate   float64           `json:"rxRate"`
	TxRate   float64           `json:"txRate"`
	Health   string            `json:"health,omitempty"`
	Networks []string          `json:"networks,omitempty"`
}

type DockerOverview struct {
	Available  bool        `json:"available"`
	Error      string      `json:"error,omitempty"`
	Version    string      `json:"version,omitempty"`
	Containers []Container `json:"containers"`
	Images     int         `json:"images"`
}

func (d *Docker) Overview(procs []Proc) DockerOverview {
	ov := DockerOverview{Available: d.Available(), Containers: []Container{}}
	if !ov.Available {
		return ov
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var ver struct{ Version string }
	if err := d.getJSON(ctx, "/version", &ver); err != nil {
		ov.Error = err.Error()
		return ov
	}
	ov.Version = ver.Version
	var raw []struct {
		Id, Image, State, Status string
		Names                    []string
		Created                  int64
		Ports                    []dockerPort
		Labels                   map[string]string
		NetworkSettings          struct {
			Networks map[string]struct{ IPAddress string }
		}
	}
	if err := d.getJSON(ctx, "/containers/json?all=1", &raw); err != nil {
		ov.Error = err.Error()
		return ov
	}
	var info struct{ Images int }
	d.getJSON(ctx, "/info", &info)
	ov.Images = info.Images

	byUnit := map[string][]Proc{}
	for _, p := range procs {
		if strings.HasPrefix(p.Unit, "docker-") {
			byUnit[p.Unit] = append(byUnit[p.Unit], p)
		}
	}
	for _, r := range raw {
		c := Container{ID: r.Id, Image: r.Image, State: r.State, Status: r.Status, Created: r.Created, Labels: r.Labels}
		if len(r.Names) > 0 {
			c.Name = strings.TrimPrefix(r.Names[0], "/")
		}
		c.Project, c.Service = r.Labels["com.docker.compose.project"], r.Labels["com.docker.compose.service"]
		seen := map[string]bool{}
		for _, p := range r.Ports {
			s := fmt.Sprintf("%d/%s", p.PrivatePort, p.Type)
			if p.PublicPort > 0 {
				ip := p.IP
				if ip == "" || ip == "0.0.0.0" || ip == "::" {
					ip = "*"
				}
				s = fmt.Sprintf("%s:%d→%d/%s", ip, p.PublicPort, p.PrivatePort, p.Type)
				s = strings.Replace(s, "*:", "", 1)
			}
			if !seen[s] {
				seen[s] = true
				c.Ports = append(c.Ports, s)
			}
		}
		for n, nw := range r.NetworkSettings.Networks {
			if nw.IPAddress != "" {
				c.Networks = append(c.Networks, n+" "+nw.IPAddress)
			} else {
				c.Networks = append(c.Networks, n)
			}
		}
		if i := strings.Index(r.Status, "(healthy)"); i >= 0 {
			c.Health = "healthy"
		} else if strings.Contains(r.Status, "(unhealthy)") {
			c.Health = "unhealthy"
		} else if strings.Contains(r.Status, "health: starting") {
			c.Health = "starting"
		}
		if r.State == "running" {
			unit := "docker-" + r.Id + ".scope"
			for _, p := range byUnit[unit] {
				c.CPU += p.CPU
				c.Procs++
			}
			cg := "/sys/fs/cgroup/system.slice/" + unit
			c.Mem = atou(readStr(cg + "/memory.current"))
			if m := readStr(cg + "/memory.max"); m != "" && m != "max" {
				c.MemLimit = atou(m)
			}
			if c.Mem == 0 {
				for _, p := range byUnit[unit] {
					c.Mem += p.RSS
				}
			}
			if _, host := r.NetworkSettings.Networks["host"]; !host {
				c.RxRate, c.TxRate = d.netRates(ctx, r.Id)
			}
		}
		ov.Containers = append(ov.Containers, c)
	}
	sort.Slice(ov.Containers, func(i, j int) bool {
		a, b := ov.Containers[i], ov.Containers[j]
		if a.Project != b.Project {
			return a.Project < b.Project
		}
		return a.Name < b.Name
	})
	return ov
}

// netRates — скорость сети контейнера по /proc/<pid>/net/dev его сетевого пространства имён.
func (d *Docker) netRates(ctx context.Context, id string) (float64, float64) {
	d.mu.Lock()
	cp, ok := d.pidAt[id]
	d.mu.Unlock()
	if !ok || time.Since(cp.at) > 30*time.Second {
		var ins struct{ State struct{ Pid int } }
		if d.getJSON(ctx, "/containers/"+id+"/json", &ins) != nil {
			return 0, 0
		}
		cp = cachedPid{ins.State.Pid, time.Now()}
		d.mu.Lock()
		d.pidAt[id] = cp
		d.mu.Unlock()
	}
	if cp.pid <= 0 {
		return 0, 0
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/net/dev", cp.pid))
	if err != nil {
		return 0, 0
	}
	var rx, tx uint64
	for _, l := range strings.Split(string(b), "\n") {
		name, rest, ok := strings.Cut(l, ":")
		if !ok || strings.TrimSpace(name) == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) >= 9 {
			rx += atou(f[0])
			tx += atou(f[8])
		}
	}
	now := time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	prev, ok := d.netPrev[id]
	d.netPrev[id] = netPrev{rx, tx, now}
	if !ok || rx < prev.rx || tx < prev.tx {
		return 0, 0
	}
	dt := now.Sub(prev.at).Seconds()
	if dt <= 0 {
		return 0, 0
	}
	return float64(rx-prev.rx) / dt, float64(tx-prev.tx) / dt
}

// ---------- действия ----------

var idRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.\-]{0,127}$`)

func (d *Docker) Action(id, action string) error {
	if !idRe.MatchString(id) {
		return errors.New("неверный id контейнера")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	var resp *http.Response
	var err error
	switch action {
	case "start", "stop", "restart", "pause", "unpause", "kill":
		path := "/containers/" + id + "/" + action
		if action == "stop" || action == "restart" {
			path += "?t=15"
		}
		resp, err = d.req(ctx, "POST", path, nil)
	case "remove":
		resp, err = d.req(ctx, "DELETE", "/containers/"+id+"?force=1", nil)
	default:
		return errors.New("неизвестное действие")
	}
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// ---------- inspect ----------

func (d *Docker) Inspect(id string) (map[string]any, error) {
	if !idRe.MatchString(id) {
		return nil, errors.New("неверный id контейнера")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var x struct {
		Id, Name, Created, Image, Driver, Platform string
		RestartCount                               int
		State                                      struct {
			Status                                  string
			Running, Paused, Restarting, OOMKilled bool
			Pid, ExitCode                           int
			Error, StartedAt, FinishedAt            string
			Health                                  *struct {
				Status        string
				FailingStreak int
				Log           []struct {
					Start    string
					ExitCode int
					Output   string
				}
			}
		}
		Config struct {
			Image, User, WorkingDir, Hostname string
			Env, Cmd, Entrypoint              []string
			Labels                            map[string]string
			Tty                               bool
		}
		HostConfig struct {
			RestartPolicy struct {
				Name              string
				MaximumRetryCount int
			}
			NetworkMode, PidMode string
			Privileged           bool
			Memory, NanoCpus     int64
			CapAdd               []string
			Binds                []string
		}
		Mounts []struct {
			Type, Source, Destination, Mode string
			RW                              bool
		}
		NetworkSettings struct {
			Ports    map[string][]struct{ HostIp, HostPort string }
			Networks map[string]struct {
				IPAddress, Gateway, MacAddress, GlobalIPv6Address string
				Aliases                                           []string
			}
		}
	}
	if err := d.getJSON(ctx, "/containers/"+id+"/json", &x); err != nil {
		return nil, err
	}
	var img struct {
		RepoTags []string
		Size     int64
		Created  string
	}
	d.getJSON(ctx, "/images/"+url.PathEscape(x.Image)+"/json", &img)
	return map[string]any{
		"id": x.Id, "name": strings.TrimPrefix(x.Name, "/"), "created": x.Created, "imageId": x.Image, "imageTags": img.RepoTags, "imageSize": img.Size,
		"restartCount": x.RestartCount, "state": x.State, "config": x.Config, "hostConfig": x.HostConfig, "mounts": x.Mounts,
		"ports": x.NetworkSettings.Ports, "networks": x.NetworkSettings.Networks, "platform": x.Platform,
	}, nil
}

// ---------- логи ----------

// demux разбирает мультиплексированный поток Docker (8-байтовые заголовки) или сырой TTY-поток.
func demux(b []byte) []byte {
	if len(b) < 8 || b[0] > 2 || b[1] != 0 || b[2] != 0 || b[3] != 0 {
		return b
	}
	var out bytes.Buffer
	for len(b) >= 8 {
		n := int(binary.BigEndian.Uint32(b[4:8]))
		if 8+n > len(b) {
			out.Write(b[8:])
			break
		}
		out.Write(b[8 : 8+n])
		b = b[8+n:]
	}
	return out.Bytes()
}

func (d *Docker) Logs(id string, tail int, since string, q string) ([]string, error) {
	if !idRe.MatchString(id) {
		return nil, errors.New("неверный id контейнера")
	}
	if tail <= 0 || tail > 5000 {
		tail = 300
	}
	v := url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "tail": {fmt.Sprint(tail)}}
	if sinceRe.MatchString(since) {
		dur, _ := time.ParseDuration(strings.Replace(since, "d", "h", 1))
		if strings.HasSuffix(since, "d") {
			dur *= 24
		}
		v.Set("since", fmt.Sprint(time.Now().Add(-dur).Unix()))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp, err := d.req(ctx, "GET", "/containers/"+id+"/logs?"+v.Encode(), nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	lines := splitLines(strings.ReplaceAll(string(demux(b)), "\r\n", "\n"))
	if q != "" {
		ql := strings.ToLower(q)
		f := lines[:0]
		for _, l := range lines {
			if strings.Contains(strings.ToLower(l), ql) {
				f = append(f, l)
			}
		}
		lines = f
	}
	return lines, nil
}

// ---------- exec ----------

func (d *Docker) Exec(id, cmd string) (string, int, error) {
	if !idRe.MatchString(id) {
		return "", -1, errors.New("неверный id контейнера")
	}
	if strings.TrimSpace(cmd) == "" {
		return "", -1, errors.New("пустая команда")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	resp, err := d.req(ctx, "POST", "/containers/"+id+"/exec", map[string]any{
		"AttachStdout": true, "AttachStderr": true, "Tty": false, "Cmd": []string{"sh", "-c", cmd},
	})
	if err != nil {
		return "", -1, err
	}
	var ex struct{ Id string }
	json.NewDecoder(resp.Body).Decode(&ex)
	resp.Body.Close()
	resp, err = d.req(ctx, "POST", "/exec/"+ex.Id+"/start", map[string]any{"Detach": false, "Tty": false})
	if err != nil {
		return "", -1, err
	}
	b, _ := io.ReadAll(io.LimitReader(bufio.NewReader(resp.Body), 2<<20))
	resp.Body.Close()
	var st struct{ ExitCode int }
	d.getJSON(ctx, "/exec/"+ex.Id+"/json", &st)
	out := string(demux(b))
	if ctx.Err() != nil {
		out += "\n[прервано по таймауту 60 с]"
	}
	return out, st.ExitCode, nil
}

// ---------- образы ----------

type Image struct {
	ID       string   `json:"id"`
	Tags     []string `json:"tags"`
	Size     int64    `json:"size"`
	Created  int64    `json:"created"`
	Used     int      `json:"used"`
	Dangling bool     `json:"dangling"`
}

func (d *Docker) Images() ([]Image, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var raw []struct {
		Id         string
		RepoTags   []string
		Size       int64
		Created    int64
		Containers int
	}
	if err := d.getJSON(ctx, "/images/json?all=0", &raw); err != nil {
		return nil, err
	}
	var cs []struct{ ImageID string }
	d.getJSON(ctx, "/containers/json?all=1", &cs)
	used := map[string]int{}
	for _, c := range cs {
		used[c.ImageID]++
	}
	out := make([]Image, 0, len(raw))
	for _, r := range raw {
		im := Image{ID: r.Id, Size: r.Size, Created: r.Created, Used: used[r.Id]}
		for _, t := range r.RepoTags {
			if t != "<none>:<none>" {
				im.Tags = append(im.Tags, t)
			}
		}
		im.Dangling = len(im.Tags) == 0
		out = append(out, im)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created > out[j].Created })
	return out, nil
}

func (d *Docker) RemoveImage(id string) error {
	if !regexp.MustCompile(`^(sha256:)?[a-f0-9]{12,64}$`).MatchString(id) {
		return errors.New("неверный id образа")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	resp, err := d.req(ctx, "DELETE", "/images/"+id, nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

func (d *Docker) PruneImages() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	resp, err := d.req(ctx, "POST", `/images/prune?filters=`+url.QueryEscape(`{"dangling":["true"]}`), nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var r struct {
		ImagesDeleted  []any
		SpaceReclaimed int64
	}
	json.NewDecoder(resp.Body).Decode(&r)
	return fmt.Sprintf("удалено образов: %d, освобождено %.1f МБ", len(r.ImagesDeleted), float64(r.SpaceReclaimed)/1e6), nil
}
