// >>> OPENFRAME(macos-disk-encryption): the FileVault profile — openframe/docs/macos-disk-encryption.md

package mobileconfig

import "text/template"

// OpenframeFileVaultOptions are the keys required to execute an OpenframeFileVaultTemplate.
type OpenframeFileVaultOptions struct {
	PayloadIdentifier string
	PayloadName       string
	// Certificate is the DER certificate the Mac encrypts its recovery key with, in base64.
	Certificate string
}

// OpenframeFileVaultTemplate turns FileVault on at the next login, sends the recovery key to the MDM server and keeps
// FileVault from being turned off.
var OpenframeFileVaultTemplate = template.Must(template.New("").Funcs(funcMap).Option("missingkey=error").Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>PayloadContent</key>
	<array>
		<dict>
			<key>Enable</key>
			<string>On</string>
			<key>Defer</key>
			<true/>
			<key>DeferDontAskAtUserLogout</key>
			<true/>
			<key>DeferForceAtUserLoginMaxBypassAttempts</key>
			<integer>0</integer>
			<key>ForceEnableInSetupAssistant</key>
			<true/>
			<key>UseRecoveryKey</key>
			<true/>
			<key>ShowRecoveryKey</key>
			<false/>
			<key>PayloadDisplayName</key>
			<string>FileVault</string>
			<key>PayloadIdentifier</key>
			<string>{{ .PayloadIdentifier | xml }}.enable</string>
			<key>PayloadType</key>
			<string>com.apple.MCX.FileVault2</string>
			<key>PayloadUUID</key>
			<string>6D3C1B52-0C0B-4B7E-9E57-2B9B7F5F6A01</string>
			<key>PayloadVersion</key>
			<integer>1</integer>
		</dict>
		<dict>
			<key>Location</key>
			<string>Your organization stores the recovery key.</string>
			<key>EncryptCertPayloadUUID</key>
			<string>6D3C1B52-0C0B-4B7E-9E57-2B9B7F5F6A03</string>
			<key>PayloadDisplayName</key>
			<string>FileVault recovery key escrow</string>
			<key>PayloadIdentifier</key>
			<string>{{ .PayloadIdentifier | xml }}.escrow</string>
			<key>PayloadType</key>
			<string>com.apple.security.FDERecoveryKeyEscrow</string>
			<key>PayloadUUID</key>
			<string>6D3C1B52-0C0B-4B7E-9E57-2B9B7F5F6A02</string>
			<key>PayloadVersion</key>
			<integer>1</integer>
		</dict>
		<dict>
			<key>PayloadContent</key>
			<data>{{ .Certificate }}</data>
			<key>PayloadDisplayName</key>
			<string>FileVault recovery key certificate</string>
			<key>PayloadIdentifier</key>
			<string>{{ .PayloadIdentifier | xml }}.certificate</string>
			<key>PayloadType</key>
			<string>com.apple.security.pkcs1</string>
			<key>PayloadUUID</key>
			<string>6D3C1B52-0C0B-4B7E-9E57-2B9B7F5F6A03</string>
			<key>PayloadVersion</key>
			<integer>1</integer>
		</dict>
		<dict>
			<key>dontAllowFDEDisable</key>
			<true/>
			<key>PayloadDisplayName</key>
			<string>FileVault options</string>
			<key>PayloadIdentifier</key>
			<string>{{ .PayloadIdentifier | xml }}.options</string>
			<key>PayloadType</key>
			<string>com.apple.MCX</string>
			<key>PayloadUUID</key>
			<string>6D3C1B52-0C0B-4B7E-9E57-2B9B7F5F6A04</string>
			<key>PayloadVersion</key>
			<integer>1</integer>
		</dict>
	</array>
	<key>PayloadDisplayName</key>
	<string>{{ .PayloadName | xml }}</string>
	<key>PayloadIdentifier</key>
	<string>{{ .PayloadIdentifier | xml }}</string>
	<key>PayloadScope</key>
	<string>System</string>
	<key>PayloadType</key>
	<string>Configuration</string>
	<key>PayloadUUID</key>
	<string>6D3C1B52-0C0B-4B7E-9E57-2B9B7F5F6A00</string>
	<key>PayloadVersion</key>
	<integer>1</integer>
</dict>
</plist>
`))

// <<< OPENFRAME(macos-disk-encryption)
