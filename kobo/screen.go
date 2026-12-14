package kobo

// The e-ink panel, driven through FBInk: linked in (fbink_lib.go, the fast
// path on the Kobo), or by running our fbink CLI build for every update
// (the fallback, also used by the test harness via HELLOBRO_FBINK).
//
// Either way the UI is rendered in Go and each update is one image blit.
// (On sunxi, a process can only refresh what it drew itself, so the CLI
// path can't compose the screen out of several fbink calls anyway.)

import (
	"bytes"
	"fmt"
	"image"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// ScreenInfo is the screen as FBInk has it set up.
type ScreenInfo struct {
	ViewW, ViewH      int    // what we draw into
	ScreenW, ScreenH  int    // full panel in the current rotation
	OriginX, OriginY  int    // viewport offset inside the panel
	Rota              int    // current native rotation (what FBINK_FORCE_ROTA takes)
	Canonical         int    // FB_ROTATE_* as the device is physically held: 0 UR, 1 CW, 2 UD, 3 CCW
	RotaMap           [4]int // each native rotation's canonical one
	Swap, MirX, MirY  bool
	Version, Codename string
	Device            string // name, platform and ID, as FBInk knows the device
}

func (s ScreenInfo) Landscape() bool { return s.ViewW > s.ViewH }

func (s ScreenInfo) String() string {
	return fmt.Sprintf("FBInk %s on %s: view %dx%d (origin %d,%d) screen %dx%d rota=%d canonical=%d touch swap=%v mirX=%v mirY=%v",
		s.Version, s.Codename, s.ViewW, s.ViewH, s.OriginX, s.OriginY, s.ScreenW, s.ScreenH,
		s.Rota, s.Canonical, s.Swap, s.MirX, s.MirY)
}

// fbBackend is one way of talking to FBInk.
type fbBackend interface {
	// setRota forces a native rotation (-1 = follow the gyro) and returns the new state.
	setRota(rota int) (ScreenInfo, error)
	// blit shows r of img. Waveforms: "GC16" (+flash) for full redraws,
	// "GL16" for UI updates, "DU" for fast black & white ink, "PEN" for
	// DU as it's written (sunxi's pen mode, where there is one).
	blit(img *image.Gray, r image.Rectangle, waveform string, flash bool) error
	close()
}

type screen struct {
	be   fbBackend
	info ScreenInfo

	// blit timing, logged now and then
	blits, pixels  int
	total, slowest time.Duration
	statsAt        time.Time
	inks           int // updates with pen points in them
	inkTotal       time.Duration
	inkMax         time.Duration
}

// openScreen asks FBInk for the current (gyro) orientation, then locks it,
// so a mid-session tilt can't flip our drawing.
func openScreen() (*screen, error) {
	be, err := openBackend()
	if err != nil {
		return nil, err
	}
	s := &screen{be: be, statsAt: time.Now()}
	if err := s.setRotation(-1); err != nil {
		return nil, err
	}
	if err := s.setRotation(s.info.Rota); err != nil {
		return nil, err
	}
	return s, nil
}

// openBackend prefers the linked-in FBInk, unless HELLOBRO_FBINK names a CLI to run.
func openBackend() (fbBackend, error) {
	if os.Getenv("HELLOBRO_FBINK") == "" {
		be, err := openFbinkLib()
		if err == nil {
			return be, nil
		}
		log.Printf("FBInk library: %v; falling back to the fbink CLI", err)
	}
	return &fbinkCLI{path: findFbink(), rota: -1}, nil
}

func (s *screen) setRotation(rota int) error {
	info, err := s.be.setRota(rota)
	if err != nil {
		return err
	}
	if rota >= 0 && info.Rota != rota {
		log.Printf("asked FBInk for rota %d, it reports %d", rota, info.Rota)
	}
	s.info = info
	log.Print(info)
	return nil
}

// smallInflight is how many small updates the panel is given at a time
// (fbink_lib.go has two for the others, four for the pen's): the
// pointer's arrow, a typed letter. Each is in the panel a third of a
// second, and the next, somewhere else, needn't wait for it.
const (
	smallInflight = 4
	smallArea     = 10000 // pixels: two arrows side by side
)

// panelSettle is how long the panel takes over a small update by the
// fast waveform, as last measured (0: not yet): a third of a second,
// more when it's cold. What's drawn can't be drawn over till then, so
// the pointer's old arrow is left that long before it's taken off.
var panelSettle atomic.Int64

const (
	settleDefault = 330 * time.Millisecond
	settleMargin  = 20 * time.Millisecond
)

// panelTook notes a measure of it, into a running mean. The measures
// stray (an update behind a big one takes twice as long, 600 ms and
// more), so each counts a quarter and only as far as the panel's usual
// range (a third of a second, a little less or more): thought done too
// early, an update over it waits the rest out (blit does that); thought
// done too late, the pointer, moved a little, is that much later each
// step. The first one after a start is behind the whole screen drawn.
func panelTook(d time.Duration) {
	settleSeen.n.Add(1)
	if lo := settleSeen.lo.Load(); lo == 0 || int64(d) < lo {
		settleSeen.lo.Store(int64(d))
	}
	if int64(d) > settleSeen.hi.Load() {
		settleSeen.hi.Store(int64(d))
	}
	d = min(max(d, 250*time.Millisecond), 380*time.Millisecond)
	old := time.Duration(panelSettle.Load())
	if old == 0 {
		old = settleDefault
	}
	panelSettle.Store(int64((3*old + d) / 4))
}

// settleSeen is the measures since the log last said them: how many,
// the shortest, the longest.
var settleSeen struct{ n, lo, hi atomic.Int64 }

// settleTime is how long to leave an update before drawing over it.
func settleTime() time.Duration {
	if d := time.Duration(panelSettle.Load()); d != 0 {
		return d + settleMargin
	}
	return settleDefault + settleMargin
}

func (s *screen) blit(img *image.Gray, r image.Rectangle, waveform string, flash bool) error {
	r = r.Intersect(img.Bounds())
	if r.Empty() {
		return nil
	}
	start := time.Now()
	err := s.be.blit(img, r, waveform, flash)
	d := time.Since(start)
	s.blits++
	s.pixels += r.Dx() * r.Dy()
	s.total += d
	s.slowest = max(s.slowest, d)
	if time.Since(s.statsAt) > 10*time.Second {
		ink := ""
		if s.inks > 0 {
			ink = fmt.Sprintf("; ink to the panel avg %v, max %v", (s.inkTotal / time.Duration(s.inks)).Round(time.Millisecond), s.inkMax.Round(time.Millisecond))
		}
		if n := settleSeen.n.Swap(0); n != 0 {
			ink += fmt.Sprintf("; a small one's on the panel in %v (%d measured, %v to %v)", time.Duration(panelSettle.Load()).Round(time.Millisecond),
				n, time.Duration(settleSeen.lo.Swap(0)).Round(time.Millisecond), time.Duration(settleSeen.hi.Swap(0)).Round(time.Millisecond))
		}
		log.Printf("blits: %d in the last %.0fs, avg %v, slowest %v, avg %d px%s",
			s.blits, time.Since(s.statsAt).Seconds(), (s.total / time.Duration(s.blits)).Round(time.Millisecond),
			s.slowest.Round(time.Millisecond), s.pixels/s.blits, ink)
		s.blits, s.pixels, s.total, s.slowest, s.statsAt = 0, 0, 0, 0, time.Now()
		s.inks, s.inkTotal, s.inkMax = 0, 0, 0
	}
	return err
}

// inkSent counts how long pen points took to go to the panel: from the
// touch to the update's ioctl, waits for the panel included.
func (s *screen) inkSent(d time.Duration) {
	s.inks++
	s.inkTotal += d
	s.inkMax = max(s.inkMax, d)
}

func (s *screen) close() { s.be.close() }

// --- the fbink CLI ---

type fbinkCLI struct {
	path string
	rota int // passed as FBINK_FORCE_ROTA to every call; -1 = gyro
}

func (c *fbinkCLI) setRota(rota int) (ScreenInfo, error) {
	c.rota = rota
	out, err := c.command("-e").Output()
	if err != nil {
		return ScreenInfo{}, fmt.Errorf("fbink -e: %w", err)
	}
	info, err := parseFbinkState(string(out))
	info.Version += " (CLI)"
	return info, err
}

func (c *fbinkCLI) blit(img *image.Gray, r image.Rectangle, waveform string, flash bool) error {
	var pgm bytes.Buffer
	fmt.Fprintf(&pgm, "P5\n%d %d\n255\n", r.Dx(), r.Dy())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		off := img.PixOffset(r.Min.X, y)
		pgm.Write(img.Pix[off : off+r.Dx()])
	}
	if waveform == "PEN" { // the CLI has no pen mode
		waveform = "DU"
	}
	args := []string{"-q", "-g", fmt.Sprintf("file=-,x=%d,y=%d", r.Min.X, r.Min.Y), "-W", waveform}
	if flash {
		args = append(args, "-f")
	}
	cmd := c.command(args...)
	cmd.Stdin = &pgm
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("fbink blit %v: %w: %s", r, err, out)
	}
	return nil
}

func (c *fbinkCLI) close() {}

func (c *fbinkCLI) command(args ...string) *exec.Cmd {
	cmd := exec.Command(c.path, args...)
	cmd.Env = os.Environ()
	if c.rota >= 0 {
		cmd.Env = append(cmd.Env, "FBINK_FORCE_ROTA="+strconv.Itoa(c.rota))
	}
	return cmd
}

// parseFbinkState reads the "key=value;" dump of fbink -e.
func parseFbinkState(dump string) (ScreenInfo, error) {
	kv := map[string]string{}
	for _, field := range strings.Split(strings.TrimSpace(dump), ";") {
		if k, v, ok := strings.Cut(field, "="); ok {
			kv[strings.TrimSpace(k)] = strings.Trim(v, "'")
		}
	}
	num := func(k string) int { n, _ := strconv.Atoi(kv[k]); return n }
	s := ScreenInfo{
		ViewW: num("viewWidth"), ViewH: num("viewHeight"),
		ScreenW: num("screenWidth"), ScreenH: num("screenHeight"),
		OriginX: num("viewHoriOrigin"), OriginY: num("viewVertOrigin"),
		Rota:    num("currentRota"),
		Swap:    kv["touchSwapAxes"] == "1",
		MirX:    kv["touchMirrorX"] == "1",
		MirY:    kv["touchMirrorY"] == "1",
		Version: kv["FBINK_VERSION"], Codename: kv["deviceCodename"],
		Device: fmt.Sprintf("Kobo %s (%s, ID %s)", kv["deviceName"], kv["devicePlatform"], kv["deviceId"]),
	}
	if s.ViewW == 0 || s.ViewH == 0 {
		return s, fmt.Errorf("unexpected fbink -e output: %q", dump)
	}
	// rotationMap='{ a, b, c, d }': index is native, value is canonical.
	s.Canonical, s.RotaMap = s.Rota, [4]int{0, 1, 2, 3}
	m := strings.Fields(strings.NewReplacer("{", "", "}", "", ",", " ").Replace(kv["rotationMap"]))
	if len(m) == 4 {
		for i := range m {
			s.RotaMap[i], _ = strconv.Atoi(m[i])
		}
		if s.Rota >= 0 && s.Rota < 4 {
			s.Canonical = s.RotaMap[s.Rota]
		}
	}
	return s, nil
}

// findFbink returns our image-capable build, shipped next to the binary.
// (KOReader's and KFMon's fbink can't show images.)
func findFbink() string {
	if p := os.Getenv("HELLOBRO_FBINK"); p != "" {
		return p
	}
	exe, err := os.Executable()
	if err != nil {
		return "fbink"
	}
	return filepath.Join(filepath.Dir(exe), "fbink")
}
