package facts

import (
	"bufio"
	"os"
	"os/user"
	"runtime"
	"strings"
)

func Collect() map[string]string {
	hostname, _ := os.Hostname()
	username := os.Getenv("USER")
	if current, err := user.Current(); err == nil && current.Username != "" {
		username = current.Username
	}
	if username == "" {
		username = os.Getenv("USERNAME")
	}
	return map[string]string{
		"os":       runtime.GOOS,
		"arch":     runtime.GOARCH,
		"hostname": hostname,
		"user":     username,
		"distro":   distro(),
	}
}

func distro() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	case "windows":
		return "windows"
	case "linux":
		file, err := os.Open("/etc/os-release")
		if err == nil {
			defer file.Close()
			scanner := bufio.NewScanner(file)
			for scanner.Scan() {
				line := scanner.Text()
				if strings.HasPrefix(line, "ID=") {
					return strings.Trim(strings.TrimPrefix(line, "ID="), `"'`)
				}
			}
		}
		return "linux"
	default:
		return runtime.GOOS
	}
}
