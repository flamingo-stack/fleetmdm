// >>> OPENFRAME(windows-lock): Fleet Free locks Windows hosts with BitLocker — openframe/docs/windows-lock.md

package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fleetdm/fleet/v4/server/authz"
	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm"
)

var (
	errOpenframeLockNoKey = fleet.NewInvalidArgumentError("host_id",
		"Lock needs BitLocker. Fleet has no recovery key it can read for this PC, so a locked PC couldn't be started again.")
	errOpenframeLockNoScripts = fleet.NewInvalidArgumentError("host_id",
		"Can't lock the host because fleetd doesn't run scripts on it.")
)

// OpenframeLockWindowsHost queues the lock of a Windows host: a script that forces the system drive into BitLocker
// recovery and restarts the PC, after checking on the PC that the recovery key Fleet holds unlocks the drive.
func (svc *Service) OpenframeLockWindowsHost(ctx context.Context, hostID uint, message string) (bool, error) {
	if err := svc.authz.Authorize(ctx, &fleet.Host{}, fleet.ActionList); err != nil {
		return false, err
	}
	host, err := svc.ds.Host(ctx, hostID)
	if err != nil {
		return false, ctxerr.Wrap(ctx, err, "get host")
	}
	if host.FleetPlatform() != "windows" {
		return false, nil
	}
	if err := svc.authz.Authorize(ctx, fleet.MDMCommandAuthz{TeamID: host.TeamID}, fleet.ActionWrite); err != nil {
		return false, err
	}

	if err := openframeValidateWindowsLockMessage(message); err != nil {
		return false, ctxerr.Wrap(ctx, err)
	}
	if host.OrbitNodeKey == nil || *host.OrbitNodeKey == "" || host.ScriptsEnabled == nil || !*host.ScriptsEnabled {
		return false, ctxerr.Wrap(ctx, errOpenframeLockNoScripts)
	}

	lockWipe, err := svc.ds.GetHostLockWipeStatus(ctx, host)
	if err != nil {
		return false, ctxerr.Wrap(ctx, err, "get host lock/wipe status")
	}
	switch {
	case lockWipe.IsPendingLock():
		return false, ctxerr.Wrap(ctx, fleet.NewInvalidArgumentError("host_id", "Host has pending lock request. The host will lock when it comes online."))
	case lockWipe.IsPendingUnlock():
		return false, ctxerr.Wrap(ctx, fleet.NewInvalidArgumentError("host_id", "Host has pending unlock request. Host cannot be locked again until unlock is complete."))
	case lockWipe.IsPendingWipe():
		return false, ctxerr.Wrap(ctx, fleet.NewInvalidArgumentError("host_id", "Host has pending wipe request. The host will be wiped when it comes online."))
	case lockWipe.IsLocked():
		return false, ctxerr.Wrap(ctx, fleet.NewInvalidArgumentError("host_id", "Host is already locked."))
	case lockWipe.IsWiped():
		return false, ctxerr.Wrap(ctx, fleet.NewInvalidArgumentError("host_id", "Host is already wiped.").WithStatus(http.StatusConflict))
	}

	keyHash, err := svc.openframeWindowsRecoveryKeyHash(ctx, host)
	if err != nil {
		return false, err
	}

	request := &fleet.HostScriptRequestPayload{
		HostID:         host.ID,
		ScriptContents: openframeWindowsLockScript(keyHash, message),
	}
	user := authz.UserFromContext(ctx)
	if user != nil {
		request.UserID = &user.ID
	}
	if err := svc.ds.LockHostViaScript(ctx, request, host.FleetPlatform()); err != nil {
		return false, ctxerr.Wrap(ctx, err, "lock windows host")
	}

	if err := svc.NewActivity(ctx, user, fleet.ActivityTypeLockedHost{
		HostID:          host.ID,
		HostDisplayName: host.DisplayName(),
	}); err != nil {
		return false, ctxerr.Wrap(ctx, err, "create activity for lock host request")
	}
	return true, nil
}

func openframeValidateWindowsLockMessage(message string) error {
	if !utf8.ValidString(message) || utf8.RuneCountInString(message) > fleet.OpenframeWindowsLockMessageMaxLength {
		return fleet.NewInvalidArgumentError("message",
			"The message can have up to "+strconv.Itoa(fleet.OpenframeWindowsLockMessageMaxLength)+" characters.")
	}
	if strings.IndexFunc(message, unicode.IsControl) >= 0 {
		return fleet.NewInvalidArgumentError("message", "The message can't have line breaks or other control characters.")
	}
	return nil
}

// openframeWindowsRecoveryKeyHash returns the SHA-256 of the host's current BitLocker recovery key, which the lock script
// looks for among the drive's recovery passwords. An archived key is not used: it may be of another disk.
func (svc *Service) openframeWindowsRecoveryKeyHash(ctx context.Context, host *fleet.Host) (string, error) {
	key, err := svc.ds.GetHostDiskEncryptionKey(ctx, host.ID)
	switch {
	case fleet.IsNotFound(err):
		return "", ctxerr.Wrap(ctx, errOpenframeLockNoKey)
	case err != nil:
		return "", ctxerr.Wrap(ctx, err, "get host disk encryption key")
	case key.Base64Encrypted == "":
		return "", ctxerr.Wrap(ctx, errOpenframeLockNoKey)
	}
	cert, err := svc.openframeWindowsWSTEPCertificate(ctx, host.TeamID, fleet.IsOpenframeSharedMode())
	if err != nil {
		return "", ctxerr.Wrap(ctx, err, "get the WSTEP certificate to decrypt the recovery key")
	}
	decrypted, err := mdm.DecryptBase64CMS(key.Base64Encrypted, cert.Leaf, cert.PrivateKey)
	recoveryKey := strings.TrimSpace(string(decrypted))
	if err != nil || recoveryKey == "" {
		svc.logger.WarnContext(ctx, "the host's BitLocker recovery key can't be decrypted, not locking", "host_id", host.ID, "err", err)
		return "", ctxerr.Wrap(ctx, errOpenframeLockNoKey)
	}
	sum := sha256.Sum256([]byte(recoveryKey))
	return hex.EncodeToString(sum[:]), nil
}

// openframeQueueWindowsUnlock queues, in OpenFrame mode, the unlock script of a locked Windows host that checks in: a
// locked PC is back only once someone typed its recovery key.
func (svc *Service) openframeQueueWindowsUnlock(ctx context.Context, host *fleet.Host) {
	if !fleet.OpenframeWindowsLockEnabled(ctx) || host.FleetPlatform() != "windows" {
		return
	}
	if _, err := svc.ds.OpenframeQueueWindowsUnlock(ctx, host.ID, openframeWindowsUnlockScript, fleet.OpenframeWindowsUnlockDelay); err != nil {
		svc.logger.ErrorContext(ctx, "failed to queue the unlock script of a locked Windows host", "host_id", host.ID, "err", err)
		ctxerr.Handle(ctx, err)
	}
}

// openframeRecordWindowsLockResult records, in OpenFrame mode, what the lock or unlock script of a Windows host did. An
// unlock that failed records nothing: it is tried again.
func (svc *Service) openframeRecordWindowsLockResult(ctx context.Context, host *fleet.Host, action string, result *fleet.HostScriptResult) {
	if !fleet.OpenframeWindowsLockEnabled(ctx) || host.FleetPlatform() != "windows" || result == nil || result.Canceled || result.ExitCode == nil {
		return
	}
	succeeded := *result.ExitCode == 0
	var activity fleet.ActivityDetails
	switch {
	case action == "lock_ref" && succeeded:
		activity = fleet.ActivityTypeOpenframeLockCompletedHost{HostID: host.ID, HostDisplayName: host.DisplayName(), HostPlatform: host.Platform}
	case action == "lock_ref":
		activity = fleet.ActivityTypeOpenframeLockFailedHost{
			HostID: host.ID, HostDisplayName: host.DisplayName(), HostPlatform: host.Platform, ExitCode: int(*result.ExitCode),
		}
	case action == "unlock_ref" && succeeded:
		activity = fleet.ActivityTypeUnlockedHost{HostID: host.ID, HostDisplayName: host.DisplayName(), HostPlatform: host.Platform}
	default:
		return
	}
	if err := svc.NewActivity(context.WithoutCancel(ctx), nil, activity); err != nil {
		svc.logger.ErrorContext(ctx, "failed to create the activity of a Windows lock result", "host_id", host.ID, "activity", activity.ActivityName(), "err", err)
		ctxerr.Handle(ctx, err)
	}
}

const openframeWindowsLockState = `$drive = $env:SystemDrive
$stateKey = 'HKLM:\SOFTWARE\OpenFrame\BitLockerLock'
$policyKey = 'HKLM:\SOFTWARE\Policies\Microsoft\FVE'

function Restore-RecoveryMessage($state) {
    if ($state.MessageSet -ne 1) { return }
    foreach ($name in 'RecoveryKeyMessageSource', 'RecoveryKeyMessage') {
        $previous = $state."Previous$name"
        if ($null -eq $previous) {
            Remove-ItemProperty -Path $policyKey -Name $name -ErrorAction SilentlyContinue
        } elseif ($name -eq 'RecoveryKeyMessageSource') {
            Set-ItemProperty -Path $policyKey -Name $name -Value $previous -Type DWord
        } else {
            Set-ItemProperty -Path $policyKey -Name $name -Value $previous
        }
    }
}
`

const openframeWindowsLockScriptTemplate = `$ErrorActionPreference = 'Stop'
$keyHash = '{{KEY_HASH}}'
$message = [Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('{{MESSAGE}}'))
` + openframeWindowsLockState + `
try {
    $volume = Get-BitLockerVolume -MountPoint $drive
} catch {
    Write-Output "BitLocker isn't available on this PC: $_"
    exit 2
}
if ($volume.ProtectionStatus -ne 'On') {
    Write-Output "BitLocker doesn't protect $drive."
    exit 2
}

$sha256 = [Security.Cryptography.SHA256]::Create()
$keyOnDrive = $false
foreach ($protector in $volume.KeyProtector) {
    if ($protector.KeyProtectorType -ne 'RecoveryPassword') { continue }
    $bytes = [Text.Encoding]::UTF8.GetBytes($protector.RecoveryPassword.Trim())
    $hash = -join ($sha256.ComputeHash($bytes) | ForEach-Object { $_.ToString('x2') })
    if ($hash -eq $keyHash) { $keyOnDrive = $true }
}
if (-not $keyOnDrive) {
    Write-Output "The recovery key Fleet holds for this PC doesn't unlock $drive."
    exit 3
}

$tpm = @($volume.KeyProtector | Where-Object { "$($_.KeyProtectorType)" -like 'Tpm*' })
if (@($tpm | Where-Object { "$($_.KeyProtectorType)" -ne 'Tpm' }).Count -gt 0) {
    Write-Output "$drive has a TPM protector with a PIN or a startup key, which the lock would delete and can't restore."
    exit 4
}

$state = Get-ItemProperty -Path $stateKey -ErrorAction SilentlyContinue
if ($null -eq $state) {
    New-Item -Path $stateKey -Force | Out-Null
    $policy = Get-ItemProperty -Path $policyKey -ErrorAction SilentlyContinue
    foreach ($name in 'RecoveryKeyMessageSource', 'RecoveryKeyMessage') {
        if ($null -ne $policy -and $null -ne $policy.$name) {
            Set-ItemProperty -Path $stateKey -Name "Previous$name" -Value $policy.$name
        }
    }
    Set-ItemProperty -Path $stateKey -Name HadTpm -Value ([int]($tpm.Count -gt 0)) -Type DWord
} elseif ($tpm.Count -gt 0) {
    Set-ItemProperty -Path $stateKey -Name HadTpm -Value 1 -Type DWord
}
Set-ItemProperty -Path $stateKey -Name LockedAt -Value ([DateTime]::UtcNow.Ticks) -Type QWord

if ($message -ne '') {
    if (-not (Test-Path $policyKey)) { New-Item -Path $policyKey | Out-Null }
    Set-ItemProperty -Path $policyKey -Name RecoveryKeyMessageSource -Value 2 -Type DWord
    Set-ItemProperty -Path $policyKey -Name RecoveryKeyMessage -Value $message
    Set-ItemProperty -Path $stateKey -Name MessageSet -Value 1 -Type DWord
}

$output = & manage-bde.exe -forcerecovery $drive 2>&1
if ($LASTEXITCODE -ne 0) {
    Write-Output "manage-bde -forcerecovery failed with exit code ${LASTEXITCODE}: $output"
    Restore-RecoveryMessage (Get-ItemProperty -Path $stateKey)
    Remove-Item -Path $stateKey -Recurse -Force
    exit 5
}

& shutdown.exe /r /f /t 30 /d p:4:1 /c 'This PC is locked. It starts again with its BitLocker recovery key.'
Write-Output "Locked $drive; the PC restarts to the BitLocker recovery screen in 30 seconds."
exit 0
`

const openframeWindowsUnlockScript = `$ErrorActionPreference = 'Stop'
` + openframeWindowsLockState + `
$state = Get-ItemProperty -Path $stateKey -ErrorAction SilentlyContinue
if ($null -eq $state) {
    Write-Output "No lock is recorded on this PC."
    exit 0
}

$bootedAt = (Get-CimInstance -ClassName Win32_OperatingSystem).LastBootUpTime.ToUniversalTime().Ticks
if ($bootedAt -le [long]$state.LockedAt) {
    Write-Output "The PC hasn't restarted since it was locked."
    exit 10
}

if ($state.HadTpm -eq 1) {
    $volume = Get-BitLockerVolume -MountPoint $drive
    if (-not ($volume.KeyProtector | Where-Object { "$($_.KeyProtectorType)" -eq 'Tpm' })) {
        try {
            Add-BitLockerKeyProtector -MountPoint $drive -TpmProtector | Out-Null
        } catch {
            Write-Output "The PC was unlocked, but its TPM protector couldn't be added back: $_"
            exit 11
        }
    }
}

Restore-RecoveryMessage $state
Remove-Item -Path $stateKey -Recurse -Force
Write-Output "Unlocked: the PC started with its recovery key."
exit 0
`

func openframeWindowsLockScript(keyHash, message string) string {
	return strings.NewReplacer(
		"{{KEY_HASH}}", keyHash,
		"{{MESSAGE}}", base64.StdEncoding.EncodeToString([]byte(message)),
	).Replace(openframeWindowsLockScriptTemplate)
}

// <<< OPENFRAME(windows-lock)
