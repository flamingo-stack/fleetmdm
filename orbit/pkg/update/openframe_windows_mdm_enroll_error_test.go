// OPENFRAME(windows-host-mdm)
package update

import (
	"errors"
	"testing"
	"time"

	"github.com/fleetdm/fleet/v4/server/fleet"
	"github.com/stretchr/testify/require"
)

type openframeEnrollErrorClient struct {
	sent []string
	err  error
}

func (c *openframeEnrollErrorClient) GetNodeKey() (string, error) { return "key", nil }

func (c *openframeEnrollErrorClient) OpenframeReportWindowsMDMEnrollError(enrollError string) error {
	if c.err != nil {
		return c.err
	}
	c.sent = append(c.sent, enrollError)
	return nil
}

type openframeNodeKeyOnly struct{}

func (openframeNodeKeyOnly) GetNodeKey() (string, error) { return "key", nil }

func TestOpenframeEnrollErrorReport(t *testing.T) {
	client := &openframeEnrollErrorClient{}
	var report openframeEnrollErrorReport
	start := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

	report.send(client, errors.New("0x80180014"), start)
	report.send(client, errors.New("0x80180014"), start.Add(time.Minute))
	require.Equal(t, []string{"0x80180014"}, client.sent, "the same error is not sent again within an hour")

	report.send(client, errors.New("0x80180005"), start.Add(2*time.Minute))
	report.send(client, errors.New("0x80180005"), start.Add(2*time.Minute+openframeEnrollErrorResendAfter))
	require.Equal(t, []string{"0x80180014", "0x80180005", "0x80180005"}, client.sent, "another error at once, the same one after an hour")

	client.err = errors.New("offline")
	report.send(client, errors.New("0x80180001"), start.Add(3*time.Hour))
	client.err = nil
	report.send(client, errors.New("0x80180001"), start.Add(3*time.Hour+time.Minute))
	require.Equal(t, "0x80180001", client.sent[len(client.sent)-1], "an error that failed to send is sent on the next attempt")

	report.send(openframeNodeKeyOnly{}, errors.New("ignored"), start)
	report.send(client, nil, start.Add(5*time.Hour))
	require.Len(t, client.sent, 4, "nothing without a reporter or an error")
}

func TestOpenframeEnrollErrorSentOnFailedEnrollment(t *testing.T) {
	client := &openframeEnrollErrorClient{}
	receiver := &windowsMDMEnrollmentConfigReceiver{Frequency: time.Hour, nodeKeyGetter: client}
	receiver.execEnrollFn = func(WindowsMDMEnrollmentArgs) error { return errors.New("0x80180014") }
	notifs := &fleet.OrbitConfig{Notifications: fleet.OrbitConfigNotifications{
		NeedsProgrammaticWindowsMDMEnrollment: true,
		WindowsMDMDiscoveryEndpoint:           "https://fleet.example.com",
	}}

	require.NoError(t, receiver.Run(notifs))
	require.Equal(t, []string{"0x80180014"}, client.sent)

	receiver = &windowsMDMEnrollmentConfigReceiver{Frequency: time.Hour, nodeKeyGetter: client}
	receiver.execEnrollFn = func(WindowsMDMEnrollmentArgs) error { return errIsWindowsServer }
	client.sent = nil
	require.NoError(t, receiver.Run(notifs))
	require.Empty(t, client.sent, "a Windows Server is not an enrollment error")
}
