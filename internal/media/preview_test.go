package media

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// writeFakeTool 造一个「看起来能执行」的假工具，测试不依赖本机装没装 ffmpeg。
func writeFakeTool(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name+exeSuffix())
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("造假工具失败: %v", err)
	}
	return path
}

// emptyPATH 把 PATH 指到一个空目录，模拟 launchd 起的 GUI 进程：
// PATH 里根本没有 Homebrew 的 bin。
func emptyPATH(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
}

func TestFindToolFallsBackToCommonInstallDirWhenPATHMisses(t *testing.T) {
	emptyPATH(t)
	t.Setenv(FFplayEnvVar, "")
	brewBin := t.TempDir()
	want := writeFakeTool(t, brewBin, "ffplay")

	got, _, err := findTool("ffplay", FFplayEnvVar, []string{"/nonexistent-dir", brewBin})
	if err != nil {
		t.Fatalf("常见目录里有 ffplay 时不该报错: %v", err)
	}
	if got != want {
		t.Fatalf("找到的是 %q，期望 %q", got, want)
	}
}

func TestFindToolErrorListsSearchedLocations(t *testing.T) {
	emptyPATH(t)
	t.Setenv(FFplayEnvVar, "")
	missingDir := t.TempDir()

	got, searched, err := findTool("ffplay", FFplayEnvVar, []string{missingDir})
	if err == nil {
		t.Fatalf("哪儿都没有时应当报错，却返回了 %q", got)
	}
	if !strings.Contains(err.Error(), missingDir) {
		t.Fatalf("报错里应列出查找过的目录 %q，实际: %v", missingDir, err)
	}
	if !strings.Contains(err.Error(), FFplayEnvVar) {
		t.Fatalf("报错里应提示 %s 兜底，实际: %v", FFplayEnvVar, err)
	}
	// 检测已经改成每次点按钮都重来一遍，提示语要明说不用重启。
	if !strings.Contains(err.Error(), "不用重启") {
		t.Fatalf("报错应说明装完直接重试即可: %v", err)
	}
	if !containsString(searched, missingDir) {
		t.Fatalf("searched 应包含 %q，实际 %v", missingDir, searched)
	}
}

func TestFindToolPrefersEnvOverride(t *testing.T) {
	emptyPATH(t)
	customDir := t.TempDir()
	// 故意起个非标准名字：环境变量指的就是这个文件本身，不是某个目录下的 ffplay。
	custom := writeFakeTool(t, customDir, "my-ffplay")
	t.Setenv(FFplayEnvVar, custom)

	otherDir := t.TempDir()
	writeFakeTool(t, otherDir, "ffplay")

	got, _, err := findTool("ffplay", FFplayEnvVar, []string{otherDir})
	if err != nil {
		t.Fatalf("环境变量指定了可执行文件时不该报错: %v", err)
	}
	if got != custom {
		t.Fatalf("应优先用 %s 指定的 %q，实际 %q", FFplayEnvVar, custom, got)
	}
}

func TestFindToolFallsThroughWhenEnvOverrideIsBad(t *testing.T) {
	emptyPATH(t)
	bad := filepath.Join(t.TempDir(), "not-here")
	t.Setenv(FFplayEnvVar, bad)
	brewBin := t.TempDir()
	want := writeFakeTool(t, brewBin, "ffplay")

	got, searched, err := findTool("ffplay", FFplayEnvVar, []string{brewBin})
	if err != nil {
		t.Fatalf("环境变量写错时应继续往下找: %v", err)
	}
	if got != want {
		t.Fatalf("应回落到 %q，实际 %q", want, got)
	}
	// 环境变量指错了是最容易被忽略的坑，清单里要原样回显。
	if !containsString(searched, FFplayEnvVar+"="+bad) {
		t.Fatalf("searched 应回显写错的环境变量，实际 %v", searched)
	}
}

func TestFindToolIgnoresDirectoryWithToolName(t *testing.T) {
	emptyPATH(t)
	t.Setenv(FFplayEnvVar, "")
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "ffplay"+exeSuffix()), 0o755); err != nil {
		t.Fatalf("造同名目录失败: %v", err)
	}

	if got, _, err := findTool("ffplay", FFplayEnvVar, []string{dir}); err == nil {
		t.Fatalf("同名目录不该被当成可执行文件，却返回了 %q", got)
	}
}

func TestFindToolIgnoresNonExecutableFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 不看执行位，靠扩展名判断")
	}
	emptyPATH(t)
	t.Setenv(FFplayEnvVar, "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ffplay"), []byte("readme"), 0o644); err != nil {
		t.Fatalf("造不可执行文件失败: %v", err)
	}

	if got, _, err := findTool("ffplay", FFplayEnvVar, []string{dir}); err == nil {
		t.Fatalf("没有执行位的文件不该被采纳，却返回了 %q", got)
	}
}

func TestSearchedLocationsDedupsAndKeepsOrder(t *testing.T) {
	shared := t.TempDir()
	t.Setenv("PATH", strings.Join([]string{shared, shared}, string(os.PathListSeparator)))

	got := searchedLocations(FFplayEnvVar, "", []string{shared, "/opt/homebrew/bin"})
	want := []string{shared, "/opt/homebrew/bin"}
	if len(got) != len(want) {
		t.Fatalf("查找位置清单应去重成 %v，实际 %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 项是 %q，期望 %q（顺序：PATH 在前，兜底目录在后）", i, got[i], want[i])
		}
	}
}

func TestFallbackDirsCoverHomebrewOnMac(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("只校验 macOS 的 Homebrew 目录")
	}
	dirs := fallbackDirs()
	// launchd 起的 GUI 进程 PATH 里没有这两个，全靠兜底目录补。
	for _, want := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
		if !containsString(dirs, want) {
			t.Fatalf("兜底目录应包含 %q，实际 %v", want, dirs)
		}
	}
}

func TestDetectPreviewToolsExplainsWhereItLooked(t *testing.T) {
	emptyPATH(t)
	t.Setenv(FFplayEnvVar, "")
	tools := DetectPreviewTools()
	if tools.FileOpener == "" {
		t.Fatal("文件管理器命令应始终有值")
	}
	// 这台机器上可能真装了 ffmpeg，两种结果都得自洽：
	// 找到了就不留清单，没找到就必须说清找过哪儿。
	if tools.FFplay == "" && len(tools.Searched) == 0 {
		t.Fatal("没找到 ffplay 时必须给出查找过的位置")
	}
	if tools.FFplay != "" && len(tools.Searched) != 0 {
		t.Fatalf("找到了 ffplay 就不该再报查找清单: %v", tools.Searched)
	}
}

func containsString(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}
