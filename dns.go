package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func (a *App) ShouldOfferDNS() bool {
	_, err := os.Stat(filepath.Join(dataDir(), "dns-offer-seen"))
	return errors.Is(err, os.ErrNotExist)
}

func (a *App) DismissDNSOffer() error {
	return os.WriteFile(filepath.Join(dataDir(), "dns-offer-seen"), nil, 0o644)
}

func (a *App) SetPublicDNS() error {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 45*time.Second)
	defer cancel()

	// Windows 10 и 11 используют один и тот же модуль DnsClient.
	const script = `
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$servers = @('1.1.1.1', '8.8.8.8')
$adapters = @(Get-NetIPConfiguration | Where-Object { $_.IPv4DefaultGateway -and $_.NetAdapter.Status -eq 'Up' })
if ($adapters.Count -eq 0) { throw 'No active network adapter with an IPv4 default gateway.' }
foreach ($adapter in $adapters) {
    $dns = Get-DnsClientServerAddress -InterfaceIndex $adapter.InterfaceIndex -AddressFamily IPv4
    Set-DnsClientServerAddress -InputObject $dns -ServerAddresses $servers
    $actual = (Get-DnsClientServerAddress -InterfaceIndex $adapter.InterfaceIndex -AddressFamily IPv4).ServerAddresses
    if (($actual -join ',') -ne ($servers -join ',')) { throw "DNS verification failed for $($adapter.InterfaceAlias)." }
}
Clear-DnsClientCache
`
	path := filepath.Join(systemDir, "WindowsPowerShell", "v1.0", "powershell.exe")
	output, err := hidden(exec.CommandContext(ctx, path, "-NoProfile", "-NonInteractive", "-Command", script)).CombinedOutput()
	if ctx.Err() != nil {
		return fmt.Errorf("истекло время ожидания смены DNS")
	}
	if err != nil {
		detail := strings.TrimSpace(string(output))
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("не удалось применить DNS ко всем активным подключениям: %s", detail)
	}
	return nil
}
