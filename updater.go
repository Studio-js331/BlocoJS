package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/lxn/walk"
)

// Atualização pelo GitHub, igual ao NVDA: o programa pergunta ao GitHub
// qual é a versão mais nova publicada e, se houver, oferece baixar e
// instalar na hora.
const githubRepo = "Studio-js331/BlocoJS"

type githubRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

func versionParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	var parts []int
	for _, p := range strings.Split(v, ".") {
		n, _ := strconv.Atoi(p)
		parts = append(parts, n)
	}
	return parts
}

func isNewer(remote, local string) bool {
	r, l := versionParts(remote), versionParts(local)
	for i := 0; i < len(r) || i < len(l); i++ {
		var rv, lv int
		if i < len(r) {
			rv = r[i]
		}
		if i < len(l) {
			lv = l[i]
		}
		if rv != lv {
			return rv > lv
		}
	}
	return false
}

// checkForUpdates roda em segundo plano. manual=true quando o usuário
// clicou em "Verificar atualizações" (aí sempre responde alguma coisa).
func checkForUpdates(app *App, manual bool) {
	go func() {
		client := &http.Client{Timeout: 20 * time.Second}
		req, err := http.NewRequest("GET",
			"https://api.github.com/repos/"+githubRepo+"/releases/latest", nil)
		if err != nil {
			return
		}
		req.Header.Set("User-Agent", "BlocoJS/"+appVersion)
		req.Header.Set("Accept", "application/vnd.github+json")
		resp, err := client.Do(req)
		if err != nil {
			if manual {
				app.mw.Synchronize(func() {
					walk.MsgBox(app.mw, "Atualizações",
						"Não foi possível verificar atualizações agora.\nConfira sua internet e tente de novo.",
						walk.MsgBoxOK|walk.MsgBoxIconWarning)
				})
			}
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode == 404 {
			if manual {
				app.mw.Synchronize(func() {
					walk.MsgBox(app.mw, "Atualizações",
						"Você já está usando a versão mais recente do BlocoJS ("+appVersion+").",
						walk.MsgBoxOK|walk.MsgBoxIconInformation)
				})
			}
			return
		}
		if resp.StatusCode != 200 {
			return
		}
		var rel githubRelease
		if json.NewDecoder(resp.Body).Decode(&rel) != nil {
			return
		}
		remote := strings.TrimPrefix(rel.TagName, "v")
		if !isNewer(remote, appVersion) {
			if manual {
				app.mw.Synchronize(func() {
					walk.MsgBox(app.mw, "Atualizações",
						"Você já está usando a versão mais recente do BlocoJS ("+appVersion+").",
						walk.MsgBoxOK|walk.MsgBoxIconInformation)
				})
			}
			return
		}
		// procura o instalador nos arquivos da versão
		var setupURL, setupName string
		for _, asset := range rel.Assets {
			lower := strings.ToLower(asset.Name)
			if strings.HasSuffix(lower, ".exe") && strings.Contains(lower, "setup") {
				setupURL = asset.BrowserDownloadURL
				setupName = asset.Name
				break
			}
		}
		app.mw.Synchronize(func() {
			msg := fmt.Sprintf("Tem uma versão nova do BlocoJS: %s (você tem a %s).\n\nBaixar e instalar agora?",
				remote, appVersion)
			result := walk.MsgBox(app.mw, "Atualização disponível", msg,
				walk.MsgBoxYesNo|walk.MsgBoxIconQuestion)
			if result != walk.DlgCmdYes {
				return
			}
			if setupURL == "" {
				walk.MsgBox(app.mw, "Atualizações",
					"A versão nova existe, mas o instalador não foi encontrado.\nBaixe em github.com/"+githubRepo+"/releases",
					walk.MsgBoxOK|walk.MsgBoxIconWarning)
				return
			}
			go downloadAndInstall(app, setupURL, setupName)
		})
	}()
}

func downloadAndInstall(app *App, url, name string) {
	app.mw.Synchronize(func() {
		_ = app.statusItem.SetText("Baixando a atualização...")
	})
	client := &http.Client{Timeout: 10 * time.Minute}
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return
	}
	req.Header.Set("User-Agent", "BlocoJS/"+appVersion)
	resp, err := client.Do(req)
	if err != nil || resp.StatusCode != 200 {
		app.mw.Synchronize(func() {
			walk.MsgBox(app.mw, "Atualizações",
				"Não foi possível baixar a atualização. Tente de novo mais tarde.",
				walk.MsgBoxOK|walk.MsgBoxIconError)
		})
		return
	}
	defer resp.Body.Close()
	dest := filepath.Join(os.TempDir(), name)
	file, err := os.Create(dest)
	if err != nil {
		return
	}
	_, err = io.Copy(file, resp.Body)
	_ = file.Close()
	if err != nil {
		app.mw.Synchronize(func() {
			walk.MsgBox(app.mw, "Atualizações",
				"O download da atualização falhou no meio. Tente de novo.",
				walk.MsgBoxOK|walk.MsgBoxIconError)
		})
		return
	}
	app.mw.Synchronize(func() {
		walk.MsgBox(app.mw, "Atualizações",
			"Atualização baixada. O instalador vai abrir agora e o BlocoJS vai fechar para ele trabalhar.",
			walk.MsgBoxOK|walk.MsgBoxIconInformation)
		cmd := exec.Command(dest)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: false}
		if err := cmd.Start(); err == nil {
			os.Exit(0)
		}
	})
}

// crashGuard mostra uma mensagem se algo der muito errado, em vez de o
// programa fechar em silêncio, e guarda o erro em AppData para diagnóstico.
func crashGuard(appName string) {
	r := recover()
	if r == nil {
		return
	}
	msg := fmt.Sprintf("O %s encontrou um erro e precisa fechar.\n\nErro: %v", appName, r)
	if cfg, err := os.UserConfigDir(); err == nil {
		dir := filepath.Join(cfg, appName)
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "erro.log"),
			[]byte(time.Now().Format("2006-01-02 15:04:05")+" "+msg), 0o644)
	}
	user32 := syscall.NewLazyDLL("user32.dll")
	messageBox := user32.NewProc("MessageBoxW")
	title, _ := syscall.UTF16PtrFromString(appName)
	text, _ := syscall.UTF16PtrFromString(msg)
	messageBox.Call(0, uintptr(unsafe.Pointer(text)),
		uintptr(unsafe.Pointer(title)), 0x10) // MB_ICONERROR
	os.Exit(1)
}
