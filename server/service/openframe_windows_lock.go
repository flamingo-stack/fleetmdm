// >>> OPENFRAME(windows-lock): Fleet Free locks Windows hosts with BitLocker — openframe/docs/windows-lock.md

package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/fleetdm/fleet/v4/server/authz"
	"github.com/fleetdm/fleet/v4/server/contexts/ctxdb"
	"github.com/fleetdm/fleet/v4/server/contexts/ctxerr"
	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/fleetdm/fleet/v4/server/mdm"
	"github.com/google/uuid"
)

var (
	errOpenframeLockNoKey = fleet.NewInvalidArgumentError("host_id",
		"Lock needs BitLocker. Fleet has no recovery key it can read for this PC, so a locked PC couldn't be started again.")
	errOpenframeLockPending = fleet.NewInvalidArgumentError("host_id",
		"Host has pending lock request. The host will lock when it comes online.")
	errOpenframeLockNoScripts = fleet.NewInvalidArgumentError("host_id",
		"Can't lock the host because fleetd doesn't run scripts on it.")
	errOpenframeLockKeyReplaced = fleet.NewInvalidArgumentError("host_id",
		"The PC's recovery key is being replaced after its last unlock. Lock it once fleetd has sent the new key.")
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

	message = strings.ReplaceAll(message, "\r\n", "\n")
	if err := openframeValidateWindowsLockMessage(message); err != nil {
		return false, ctxerr.Wrap(ctx, err)
	}
	if host.OrbitNodeKey == nil || *host.OrbitNodeKey == "" || host.ScriptsEnabled == nil || !*host.ScriptsEnabled {
		return false, ctxerr.Wrap(ctx, errOpenframeLockNoScripts)
	}

	refs, err := svc.ds.OpenframeHostMDMActionRefs(ctx, host.ID)
	if err != nil {
		return false, ctxerr.Wrap(ctx, err, "get host lock/wipe references")
	}
	// read on the primary, as the references are: a lagging replica would check an older state than they were read in
	lockWipe, err := svc.ds.GetHostLockWipeStatus(ctxdb.RequirePrimary(ctx, true), host)
	if err != nil {
		return false, ctxerr.Wrap(ctx, err, "get host lock/wipe status")
	}
	if err := openframeRefuseLock(lockWipe); err != nil {
		return false, ctxerr.Wrap(ctx, err)
	}

	keyHash, err := svc.openframeWindowsRecoveryKeyHash(ctx, host)
	if err != nil {
		return false, err
	}

	request := &fleet.HostScriptRequestPayload{
		HostID:         host.ID,
		ScriptContents: openframeWindowsLockScript(uuid.NewString(), keyHash, message),
	}
	user := authz.UserFromContext(ctx)
	if user != nil {
		request.UserID = &user.ID
	}
	if err := svc.ds.OpenframeLockWindowsHostViaScript(ctx, request, refs); err != nil {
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

// openframeRefuseLock returns why a host in this state can't be locked, nil if it can.
func openframeRefuseLock(lockWipe *fleet.HostLockWipeStatus) error {
	switch {
	case lockWipe.IsPendingLock():
		return errOpenframeLockPending
	case lockWipe.IsPendingUnlock():
		return fleet.NewInvalidArgumentError("host_id", "Host has pending unlock request. Host cannot be locked again until unlock is complete.")
	case lockWipe.IsPendingWipe():
		return fleet.NewInvalidArgumentError("host_id", "Host has pending wipe request. The host will be wiped when it comes online.")
	case lockWipe.IsLocked():
		return fleet.NewInvalidArgumentError("host_id", "Host is already locked.")
	case lockWipe.IsWiped():
		return fleet.NewInvalidArgumentError("host_id", "Host is already wiped.").WithStatus(http.StatusConflict)
	}
	return nil
}

func openframeValidateWindowsLockMessage(message string) error {
	if !utf8.ValidString(message) || utf8.RuneCountInString(message) > fleet.OpenframeWindowsLockMessageMaxLength {
		return fleet.NewInvalidArgumentError("message",
			"The message can have up to "+strconv.Itoa(fleet.OpenframeWindowsLockMessageMaxLength)+" characters.")
	}
	if strings.IndexFunc(message, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) >= 0 {
		return fleet.NewInvalidArgumentError("message", "The message can't have control characters other than line breaks.")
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
	if key.Decryptable != nil && !*key.Decryptable {
		return "", ctxerr.Wrap(ctx, errOpenframeLockKeyReplaced)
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
	if _, err := svc.ds.OpenframeQueueWindowsUnlock(ctx, host.ID, openframeWindowsUnlockScript); err != nil {
		svc.logger.ErrorContext(ctx, "failed to queue the unlock script of a locked Windows host", "host_id", host.ID, "err", err)
		ctxerr.Handle(ctx, err)
	}
}

// openframeRecordWindowsLockResult records, in OpenFrame mode, what the lock or unlock script of a Windows host did. An
// unlock on a PC that hasn't restarted yet records nothing; any unlock that failed is tried again later.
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
		if err := svc.ds.OpenframeReplaceWindowsRecoveryKey(context.WithoutCancel(ctx), host.ID); err != nil {
			svc.logger.ErrorContext(ctx, "failed to mark the recovery key of an unlocked Windows host to be replaced", "host_id", host.ID, "err", err)
			ctxerr.Handle(ctx, err)
		}
		activity = fleet.ActivityTypeUnlockedHost{HostID: host.ID, HostDisplayName: host.DisplayName(), HostPlatform: host.Platform}
	case action == "unlock_ref" && *result.ExitCode != fleet.OpenframeWindowsUnlockNotRestarted:
		activity = fleet.ActivityTypeOpenframeUnlockFailedHost{
			HostID: host.ID, HostDisplayName: host.DisplayName(), HostPlatform: host.Platform, ExitCode: int(*result.ExitCode),
		}
	default:
		return
	}
	if err := svc.NewActivity(context.WithoutCancel(ctx), nil, activity); err != nil {
		svc.logger.ErrorContext(ctx, "failed to create the activity of a Windows lock result", "host_id", host.ID, "activity", activity.ActivityName(), "err", err)
		ctxerr.Handle(ctx, err)
	}
}

// openframeWindowsLockCommon is what the lock and unlock scripts share. The lock is recorded under stateKey; the
// volatile bootKey, which Windows drops at restart, says the PC hasn't restarted since; a startup task runs the unlock
// script on the PC itself, so the TPM protector comes back even when fleetd doesn't; BitLockerLastLockId under
// rootKey keeps the last lock that ran, so a lock fleetd runs again after its result was lost does nothing. A PC
// unlocked without its TPM protector keeps stateKey, marked Unlocked, and the task, which adds the protector later.
// A PC that had no recovery message policy gets source 1, the default message: Windows copies the message to the boot
// data, and leaves the lock's message there when the policy is only removed.
const openframeWindowsLockCommon = `$drive = $env:SystemDrive
$rootKey = 'HKLM:\SOFTWARE\OpenFrame'
$stateKey = 'HKLM:\SOFTWARE\OpenFrame\BitLockerLock'
$bootKeyPath = 'SOFTWARE\OpenFrame\BitLockerLockBoot'
$policyKey = 'HKLM:\SOFTWARE\Policies\Microsoft\FVE'
$taskPath = '\OpenFrame\'
$taskName = 'BitLocker unlock'

function Restore-RecoveryMessage($state) {
    if ($state.MessageSet -ne 1) { return }
    if (-not (Test-Path $policyKey)) { New-Item -Path $policyKey -Force | Out-Null }
    foreach ($name in 'RecoveryKeyMessageSource', 'RecoveryKeyMessage') {
        $previous = $state."Previous$name"
        if ($null -eq $previous -and $name -eq 'RecoveryKeyMessageSource') {
            Set-ItemProperty -Path $policyKey -Name $name -Value 1 -Type DWord
        } elseif ($null -eq $previous) {
            Remove-ItemProperty -Path $policyKey -Name $name -ErrorAction SilentlyContinue
        } elseif ($name -eq 'RecoveryKeyMessageSource') {
            Set-ItemProperty -Path $policyKey -Name $name -Value $previous -Type DWord
        } else {
            Set-ItemProperty -Path $policyKey -Name $name -Value $previous
        }
    }
}

function Set-TpmProtectorPending {
    Set-ItemProperty -Path $stateKey -Name Unlocked -Value 1 -Type DWord
    foreach ($name in 'MessageSet', 'PreviousRecoveryKeyMessageSource', 'PreviousRecoveryKeyMessage') {
        Remove-ItemProperty -Path $stateKey -Name $name -ErrorAction SilentlyContinue
    }
    Remove-Item -Path "HKLM:\$bootKeyPath" -Recurse -Force -ErrorAction SilentlyContinue
}

function Remove-LockState {
    Remove-Item -Path $stateKey -Recurse -Force -ErrorAction SilentlyContinue
    Remove-Item -Path "HKLM:\$bootKeyPath" -Recurse -Force -ErrorAction SilentlyContinue
    Unregister-ScheduledTask -TaskPath $taskPath -TaskName $taskName -Confirm:$false -ErrorAction SilentlyContinue
}
`

const openframeWindowsUnlockScript = `$ErrorActionPreference = 'Stop'
` + openframeWindowsLockCommon + `
$state = Get-ItemProperty -Path $stateKey -ErrorAction SilentlyContinue
if ($null -eq $state) {
    Unregister-ScheduledTask -TaskPath $taskPath -TaskName $taskName -Confirm:$false -ErrorAction SilentlyContinue
    Write-Output "No lock is recorded on this PC."
    exit 0
}

if (Test-Path "HKLM:\$bootKeyPath") {
    Write-Output "The PC hasn't restarted since it was locked."
    exit 10
}

$tpmError = $null
try {
    $volume = Get-BitLockerVolume -MountPoint $drive
    if ($state.HadTpm -eq 1 -and -not ($volume.KeyProtector | Where-Object { "$($_.KeyProtectorType)" -eq 'Tpm' })) {
        Add-BitLockerKeyProtector -MountPoint $drive -TpmProtector | Out-Null
    }
    if ($volume.ProtectionStatus -ne 'On') {
        Resume-BitLocker -MountPoint $drive | Out-Null
    }
} catch {
    $tpmError = "$_"
}

Restore-RecoveryMessage $state
if ($null -ne $tpmError) {
    Set-TpmProtectorPending
    Write-Output "Unlocked: the PC started with its recovery key. Its TPM protector or BitLocker protection couldn't be brought back; the next start tries again: $tpmError"
    exit 0
}
Remove-LockState
Write-Output "Unlocked: the PC started with its recovery key."
exit 0
`

const openframeWindowsLockScriptTemplate = `$ErrorActionPreference = 'Stop'
$lockId = '{{LOCK_ID}}'
$keyHash = '{{KEY_HASH}}'
$message = ([Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('{{MESSAGE}}')) -split "\r?\n") -join [Environment]::NewLine
$unlockCommand = '{{UNLOCK_COMMAND}}'
` + openframeWindowsLockCommon + `
$root = Get-ItemProperty -Path $rootKey -ErrorAction SilentlyContinue
if ($null -ne $root -and $root.BitLockerLastLockId -eq $lockId) {
    Write-Output "This lock already ran on this PC."
    exit 0
}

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
$tpmPending = $null -ne $state -and $state.Unlocked -eq 1 -and $tpm.Count -eq 0
function Undo-Lock {
    Restore-RecoveryMessage (Get-ItemProperty -Path $stateKey)
    if ($tpmPending) { Set-TpmProtectorPending } else { Remove-LockState }
}
if ($null -eq $state) {
    New-Item -Path $stateKey -Force | Out-Null
}
if ($null -eq $state -or $state.Unlocked -eq 1) {
    $policy = Get-ItemProperty -Path $policyKey -ErrorAction SilentlyContinue
    foreach ($name in 'RecoveryKeyMessageSource', 'RecoveryKeyMessage') {
        if ($null -ne $policy -and $null -ne $policy.$name) {
            Set-ItemProperty -Path $stateKey -Name "Previous$name" -Value $policy.$name
        } else {
            Remove-ItemProperty -Path $stateKey -Name "Previous$name" -ErrorAction SilentlyContinue
        }
    }
    Remove-ItemProperty -Path $stateKey -Name Unlocked -ErrorAction SilentlyContinue
}
if ($null -eq $state) {
    Set-ItemProperty -Path $stateKey -Name HadTpm -Value ([int]($tpm.Count -gt 0)) -Type DWord
} else {
    if ($tpm.Count -gt 0) {
        Set-ItemProperty -Path $stateKey -Name HadTpm -Value 1 -Type DWord
    }
    if ($message -eq '' -and $state.MessageSet -eq 1) {
        Restore-RecoveryMessage $state
        Set-ItemProperty -Path $stateKey -Name MessageSet -Value 0 -Type DWord
    }
}

if ($message -ne '') {
    if (-not (Test-Path $policyKey)) { New-Item -Path $policyKey -Force | Out-Null }
    Set-ItemProperty -Path $policyKey -Name RecoveryKeyMessageSource -Value 2 -Type DWord
    Set-ItemProperty -Path $policyKey -Name RecoveryKeyMessage -Value $message
    Set-ItemProperty -Path $stateKey -Name MessageSet -Value 1 -Type DWord
}

try {
    $action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument "-NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand $unlockCommand"
    $trigger = New-ScheduledTaskTrigger -AtStartup
    $principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
    Register-ScheduledTask -TaskPath $taskPath -TaskName $taskName -Action $action -Trigger $trigger -Principal $principal -Force | Out-Null
    [Microsoft.Win32.Registry]::LocalMachine.CreateSubKey($bootKeyPath, $true, [Microsoft.Win32.RegistryOptions]::Volatile).Close()
} catch {
    Write-Output "The lock couldn't be prepared: $_"
    Undo-Lock
    exit 6
}

$ErrorActionPreference = 'Continue'
$output = & manage-bde.exe -forcerecovery $drive 2>&1
$exitCode = $LASTEXITCODE
$ErrorActionPreference = 'Stop'
if ($exitCode -ne 0) {
    Write-Output "manage-bde -forcerecovery failed with exit code ${exitCode}: $output"
    Undo-Lock
    exit 5
}

$notLocked = $null
try {
    $volume = Get-BitLockerVolume -MountPoint $drive
    if ($volume.ProtectionStatus -ne 'On') {
        Resume-BitLocker -MountPoint $drive | Out-Null
        $volume = Get-BitLockerVolume -MountPoint $drive
    }
    if ($volume.ProtectionStatus -ne 'On') {
        $notLocked = "BitLocker protection is $($volume.ProtectionStatus)"
    } elseif (@($volume.KeyProtector | Where-Object { "$($_.KeyProtectorType)" -like 'Tpm*' }).Count -gt 0) {
        $notLocked = 'the drive still has a TPM protector'
    }
} catch {
    $notLocked = "$_"
}
if ($null -ne $notLocked) {
    Write-Output "$drive would start without its recovery key, so the PC isn't locked: $notLocked"
    if ((Get-ItemProperty -Path $stateKey).HadTpm -eq 1) {
        try {
            $volume = Get-BitLockerVolume -MountPoint $drive
            if (-not ($volume.KeyProtector | Where-Object { "$($_.KeyProtectorType)" -eq 'Tpm' })) {
                Add-BitLockerKeyProtector -MountPoint $drive -TpmProtector | Out-Null
            }
            $tpmPending = $false
        } catch {
            Write-Output "Its TPM protector couldn't be added back; the next start tries again: $_"
            $tpmPending = $true
        }
    }
    if (-not $tpmPending) {
        try {
            Resume-BitLocker -MountPoint $drive | Out-Null
        } catch {
            Write-Output "BitLocker protection couldn't be turned on again; the next start tries again: $_"
            $tpmPending = $true
        }
    }
    Undo-Lock
    exit 7
}

Set-ItemProperty -Path $rootKey -Name BitLockerLastLockId -Value $lockId
& shutdown.exe /r /f /t 30 /d p:4:1 /c 'This PC is locked. It starts again with its BitLocker recovery key.'
Write-Output "Locked $drive; the PC restarts to the BitLocker recovery screen in 30 seconds."
exit 0
`

// openframeWindowsLockScript returns the lock script of one request: lockID tells a repeated run of it apart.
func openframeWindowsLockScript(lockID, keyHash, message string) string {
	return strings.NewReplacer(
		"{{LOCK_ID}}", lockID,
		"{{KEY_HASH}}", keyHash,
		"{{MESSAGE}}", base64.StdEncoding.EncodeToString([]byte(message)),
		"{{UNLOCK_COMMAND}}", openframePowerShellEncodedCommand(openframeWindowsUnlockScript),
	).Replace(openframeWindowsLockScriptTemplate)
}

// openframePowerShellEncodedCommand encodes a script for powershell.exe -EncodedCommand: base64 of its UTF-16LE text.
func openframePowerShellEncodedCommand(script string) string {
	units := utf16.Encode([]rune(script))
	b := make([]byte, 0, len(units)*2)
	for _, u := range units {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	return base64.StdEncoding.EncodeToString(b)
}

// <<< OPENFRAME(windows-lock)
