package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"zapretgui/internal/updsig"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// ---- ЗАГОТОВКА самообновления самого приложения ----
//
// Чтобы включить: впишите свой репозиторий в selfRepo ("логин/репозиторий")
// и публикуйте в Releases установщик с именем DZapret-Setup-<версия>.exe
// (тег релиза — например 1.1.0 или v1.1.0).
// Версию при сборке можно задать так: go build -ldflags "-X main.appVersion=1.1.0"

var appVersion = "1.8.5"

const selfRepo = "reedtzwm/Deliverance"

// Префикс имени установщика в релизе: <префикс><версия>.exe и рядом <то же>.exe.sig
const installerPrefix = "DZapret-Setup-"

// Публичный ключ для проверки обновлений. Парный приватный ключ лежит только у автора
// (%USERPROFILE%\.zapretgui-signing\update.key) и в репозиторий не попадает.
// Обновления без валидной подписи этим ключом отклоняются.
const updatePubKeyHex = "c6eaf0766aeaed254a4139026480eaa6bd952b43afa9e6e5e787c7316004613f"

type SelfUpdateInfo struct {
	Configured bool   `json:"configured"`
	Current    string `json:"current"`
	Latest     string `json:"latest"`
	Tag        string `json:"-"` // исходный тег релиза (может быть с «v»)
	Available  bool   `json:"available"`
	Error      string `json:"error"`
}

// CheckSelfUpdate — только проверка, ничего не скачивает.
func (a *App) CheckSelfUpdate() SelfUpdateInfo {
	info := SelfUpdateInfo{Configured: selfRepo != "", Current: appVersion}
	if !info.Configured {
		return info
	}
	ctx, cancel := context.WithTimeout(a.ctx, 25*time.Second)
	defer cancel()
	tag, err := latestTag(ctx, selfRepo)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Tag = tag
	info.Latest = strings.TrimPrefix(tag, "v")
	info.Available = versionLess(appVersion, info.Latest)
	return info
}

// Первая проверка запускается из интерфейса. Таймер продолжает работать в трее.
func (a *App) watchSelfUpdates() {
	ticker := time.NewTicker(30 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-ticker.C:
			if info := a.CheckSelfUpdate(); info.Available {
				runtime.EventsEmit(a.ctx, "self-update-available", info)
			}
		}
	}
}

// ApplySelfUpdate скачивает установщик новой версии и запускает его тихо.
// Установщик сам закроет приложение (CloseApplications) и поставит новую версию поверх.
func (a *App) ApplySelfUpdate() string {
	if !a.selfUpdateMu.TryLock() {
		return "Обновление уже выполняется"
	}
	defer a.selfUpdateMu.Unlock()

	progress := func(message string) {
		runtime.EventsEmit(a.ctx, "self-update", message)
	}
	progress("Проверяю последнюю версию…")
	info := a.CheckSelfUpdate()
	if !info.Configured {
		return "Источник обновлений не настроен"
	}
	if info.Error != "" {
		return "Ошибка проверки обновления: " + info.Error
	}
	if !info.Available {
		return "Установлена последняя версия"
	}

	name := fmt.Sprintf("%s%s.exe", installerPrefix, info.Latest)
	base := fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", selfRepo, info.Tag, name)
	dir, err := os.MkdirTemp("", "dzapret-update-")
	if err != nil {
		return "Не удалось создать папку обновления: " + err.Error()
	}
	dst := filepath.Join(dir, name)
	preserve := false
	defer func() {
		if !preserve {
			_ = os.RemoveAll(dir)
		}
	}()

	progress("Получаю подпись обновления…")
	sigBytes, err := fetchSmall(base+".sig", 4096)
	if err != nil {
		return "Не удалось получить подпись обновления: " + err.Error()
	}
	progress("Скачиваю установщик…")
	if err := download(base, dst, 200<<20, func(received, total int64) {
		if total > 0 {
			progress(fmt.Sprintf("Скачиваю установщик… %d%%", received*100/total))
		} else {
			progress(fmt.Sprintf("Скачиваю установщик… %.1f МБ", float64(received)/(1<<20)))
		}
	}); err != nil {
		return "Ошибка загрузки: " + err.Error()
	}
	progress("Проверяю подпись установщика…")
	if err := updsig.VerifyFile(updatePubKeyHex, string(sigBytes), dst); err != nil {
		return "Обновление отклонено: " + err.Error()
	}

	progress("Запускаю установщик…")
	logPath := filepath.Join(dataDir(), "selfupdate.log")
	args := []string{"/VERYSILENT", "/SUPPRESSMSGBOXES", "/CLOSEAPPLICATIONS", "/NORESTART", "/LOG=" + logPath}
	var cmd *exec.Cmd
	err = retryStart(func() error {
		cmd = exec.Command(dst, args...)
		return cmd.Start()
	}, 30, time.Second)
	preserve = true
	if err != nil {
		return "Не удалось запустить установщик: " + err.Error() + ". Файл сохранён: " + dst
	}
	go func() {
		if err := cmd.Wait(); err != nil {
			progress("Ошибка установки: " + err.Error() + ". Журнал: " + logPath)
			return
		}
		_ = os.RemoveAll(dir)
	}()
	return "Подпись проверена, установка запущена. Журнал: " + logPath
}

// retryStart вызывает start, пока он не вернёт nil (но не более attempts раз, с паузой delay).
func retryStart(start func() error, attempts int, delay time.Duration) error {
	var err error
	for i := 0; i < attempts; i++ {
		if err = start(); err == nil {
			return nil
		}
		if i < attempts-1 {
			time.Sleep(delay)
		}
	}
	return err
}

type downloadProgress struct {
	writer     io.Writer
	total      int64
	received   int64
	lastReport time.Time
	report     func(int64, int64)
}

func (p *downloadProgress) Write(data []byte) (int, error) {
	n, err := p.writer.Write(data)
	p.received += int64(n)
	if p.report != nil && time.Since(p.lastReport) >= 200*time.Millisecond {
		p.report(p.received, p.total)
		p.lastReport = time.Now()
	}
	return n, err
}

func download(url, dst string, limit int64, report func(int64, int64)) error {
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	writer := &downloadProgress{writer: f, total: resp.ContentLength, report: report}
	n, copyErr := io.Copy(writer, io.LimitReader(resp.Body, limit+1))
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if n > limit {
		return fmt.Errorf("файл слишком большой")
	}
	if report != nil {
		report(n, resp.ContentLength)
	}
	return nil
}

func fetchSmall(url string, limit int64) ([]byte, error) {
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, limit))
}

// versionLess сравнивает версии вида 1.2.3.
func versionLess(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < 3; i++ {
		x, y := 0, 0
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x < y
		}
	}
	return false
}
