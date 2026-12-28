// Command pageload is the measurement worker for scripts/bench-pages.sh.
package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

const (
	csvRows   = (10<<30)/recordBytes + 1
	tableRows = 1_000_000
	reserve   = 4 << 30
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 3 || args[0] != "--full" || (args[1] != "csv" && args[1] != "sqlite") || !filepath.IsAbs(args[2]) {
		return errors.New("use bash scripts/bench-pages.sh --full /absolute/scratch-directory")
	}
	source, root := args[1], args[2]
	// Refuse to generate data if the launcher's cgroup cap isn't active.
	group, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return err
	}
	dir := strings.TrimPrefix(strings.TrimSpace(string(group)), "0::")
	limit, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", dir, "memory.max"))
	if err != nil || strings.TrimSpace(string(limit)) != "536870912" {
		return errors.New("expected a 512 MiB cgroup memory limit")
	}
	rows, budget := tableRows, int64(128<<20)
	if source == "csv" {
		rows, budget = csvRows, csvSize(csvRows)
	}
	if err := preflight(root, budget); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 170*time.Second)
	defer cancel()
	m, err := measure(ctx, root, source, rows)
	if err != nil {
		return fmt.Errorf("%s: %w", source, err)
	}
	var usage unix.Rusage
	if err := unix.Getrusage(unix.RUSAGE_SELF, &usage); err != nil {
		return err
	}
	fmt.Printf("source=%s rows=%d bytes=%d setup=%s first_page=%s canceled_jump=%s last_page=%s peak_rss_KiB=%d\n",
		source, rows, m.bytes, m.setup, m.first, m.probe, m.last, usage.Maxrss)
	return nil
}

func preflight(root string, budget int64) error {
	var fs unix.Statfs_t
	if err := unix.Statfs(root, &fs); err != nil {
		return err
	}
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return err
	}
	defer f.Close()
	s := bufio.NewScanner(f)
	for s.Scan() {
		fields := strings.Fields(s.Text())
		if len(fields) == 3 && fields[0] == "MemAvailable:" && fields[2] == "kB" {
			kib, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				return err
			}
			return checkResources(int64(fs.Type), int64(fs.Bavail)*int64(fs.Bsize), kib*1024, budget)
		}
	}
	return errors.New("MemAvailable unavailable")
}

func checkResources(fs, disk, memory, budget int64) error {
	switch fs {
	case unix.EXT4_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC, unix.XFS_SUPER_MAGIC:
	default:
		return errors.New("choose disk-backed ext4, Btrfs or XFS storage")
	}
	if disk < budget+reserve {
		return fmt.Errorf("need at least %d free bytes including 4 GiB reserve", budget+reserve)
	}
	if memory < reserve {
		return errors.New("need at least 4 GiB available memory")
	}
	return nil
}
