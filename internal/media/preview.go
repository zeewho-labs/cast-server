package media

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// FFplayEnvVar / FFmpegEnvVar 是自动查找全落空后的兜底：工具装在冷门位置时，
// 用户不用改代码也不用调 PATH，指个绝对路径就能用。
const (
	FFplayEnvVar = "ZEEHO_FFPLAY"
	FFmpegEnvVar = "ZEEHO_FFMPEG"
)

// PreviewTools 报告本机可用的外部播放/转码工具。
// 预览一律走 exec 调用系统工具，不引入任何需要 CGO 的解码依赖。
type PreviewTools struct {
	FFplay     string `json:"ffplay"`
	FFmpeg     string `json:"ffmpeg"`
	FileOpener string `json:"fileOpener"`
	// Searched 只在没找到 ffplay 时填：UI 得告诉用户「我去哪儿找过了」，
	// 光说一句「未检测到」，用户根本无从判断是没装还是 PATH 没带上。
	Searched []string `json:"searched"`
}

// DetectPreviewTools 查找 ffplay/ffmpeg。
// 每次调用都重新解析、不缓存：用户中途 brew install ffmpeg 之后，
// 再点一次预览就该能用，不该被要求重启本工具。
func DetectPreviewTools() PreviewTools {
	tools := PreviewTools{FileOpener: fileOpener()}
	dirs := fallbackDirs()

	ffplay, searched, err := findTool("ffplay", FFplayEnvVar, dirs)
	tools.FFplay = ffplay
	if err != nil {
		tools.Searched = searched
	}
	tools.FFmpeg, _, _ = findTool("ffmpeg", FFmpegEnvVar, dirs)
	return tools
}

// findTool 先信 PATH，再挨个探常见安装目录。
//
// 为什么不能只用 exec.LookPath：macOS 上从 Finder 双击（或 `open xxx.app`）启动的
// GUI 进程继承的是 launchd 的最小 PATH（大致 /usr/bin:/bin:/usr/sbin:/sbin），
// 不含 Homebrew 的 /opt/homebrew/bin 或 /usr/local/bin，于是出现「终端里跑同一个
// 二进制好好的、双击就说没装 ffmpeg」。
//
// dirs 由调用方传入而不是函数内部写死，单测才能用 t.TempDir 造可控的查找目录，
// 不依赖跑测试的机器上真的装没装 ffmpeg。
func findTool(name, envVar string, dirs []string) (path string, searched []string, err error) {
	custom := strings.TrimSpace(os.Getenv(envVar))
	searched = searchedLocations(envVar, custom, dirs)

	if custom != "" && isExecutableFile(custom) {
		return custom, searched, nil
	}
	if found, lookErr := exec.LookPath(name); lookErr == nil {
		return found, searched, nil
	}
	for _, dir := range dirs {
		candidate := filepath.Join(dir, name+exeSuffix())
		if isExecutableFile(candidate) {
			return candidate, searched, nil
		}
	}
	return "", searched, fmt.Errorf(
		"media: 没找到 %s，已经在这些位置找过：%s。装好 ffmpeg 后直接再点一次即可（不用重启本工具），"+
			"或者用环境变量 %s 指定它的绝对路径",
		name, strings.Join(searched, "、"), envVar)
}

// searchedLocations 一次性算出完整的查找位置清单，供报错和 UI 展示。
// 它不随实际在第几个目录命中而变，用户看到的永远是「这套查找策略覆盖了哪里」。
func searchedLocations(envVar, custom string, dirs []string) []string {
	var out []string
	seen := make(map[string]bool)
	add := func(loc string) {
		if loc == "" || seen[loc] {
			return
		}
		seen[loc] = true
		out = append(out, loc)
	}
	if custom != "" {
		// 环境变量指了却没命中，多半是路径打错或文件没有执行位，值得原样回显。
		add(fmt.Sprintf("%s=%s", envVar, custom))
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		add(dir)
	}
	for _, dir := range dirs {
		add(dir)
	}
	return out
}

// fallbackDirs 列出各平台常见的安装位置，用来补 PATH 的缺口。
func fallbackDirs() []string {
	home, _ := os.UserHomeDir()
	if runtime.GOOS == "windows" {
		return windowsFallbackDirs(home)
	}
	dirs := []string{
		"/opt/homebrew/bin", // Apple Silicon 上的 Homebrew
		"/usr/local/bin",    // Intel Mac 的 Homebrew，以及手工安装的常见去处
		"/opt/local/bin",    // MacPorts
		"/usr/bin",
		"/snap/bin",
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, "bin"), filepath.Join(home, ".local", "bin"))
	}
	return dirs
}

func windowsFallbackDirs(home string) []string {
	var dirs []string
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
		if base := os.Getenv(env); base != "" {
			dirs = append(dirs, filepath.Join(base, "ffmpeg", "bin"))
		}
	}
	// winget / Chocolatey / Scoop 都不一定把自己的 shim 目录写进当前进程的 PATH。
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		dirs = append(dirs, filepath.Join(local, "Microsoft", "WinGet", "Links"))
	}
	if choco := os.Getenv("ChocolateyInstall"); choco != "" {
		dirs = append(dirs, filepath.Join(choco, "bin"))
	}
	if home != "" {
		dirs = append(dirs, filepath.Join(home, "scoop", "shims"))
	}
	return dirs
}

// isExecutableFile 用 Stat 而不是 Lstat：Homebrew 的 bin 目录里全是指向
// ../Cellar/... 的符号链接，跟到目标文件才能判断权限位。
func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return info.Mode()&0o111 != 0
}

func exeSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ""
}

func fileOpener() string {
	switch runtime.GOOS {
	case "darwin":
		return "open"
	case "windows":
		return "explorer"
	default:
		return "xdg-open"
	}
}

// PlayWithFFplay 用 ffplay 打开已落盘的裸 H.264 文件。
// 这里重新查一次 ffplay，而不是拿首屏探测的结果：点按钮的这一刻才是真相。
func PlayWithFFplay(path string) error {
	if path == "" {
		return fmt.Errorf("media: 还没有码流文件可预览")
	}
	ffplay, _, err := findTool("ffplay", FFplayEnvVar, fallbackDirs())
	if err != nil {
		return err
	}
	cmd := exec.Command(ffplay, "-hide_banner", "-loglevel", "warning", "-f", "h264", path)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("media: 启动 ffplay 失败: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// RevealInFileManager 在系统文件管理器里定位文件所在目录。
func RevealInFileManager(path string) error {
	if path == "" {
		return fmt.Errorf("media: 路径为空")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-R", path)
	case "windows":
		cmd = exec.Command("explorer", "/select,"+path)
	default:
		cmd = exec.Command("xdg-open", path)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("media: 打开文件管理器失败: %w", err)
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
