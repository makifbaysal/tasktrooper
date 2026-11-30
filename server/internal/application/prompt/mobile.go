package prompt

var mobileNotConfiguredKey = Define[struct{}]("guard.mobile_not_configured", struct{}{})
var mobileDeviceBusyKey = Define[struct{}]("guard.mobile_device_busy", struct{}{})
var mobileLocalDeviceBusyKey = Define[struct{}]("guard.mobile_local_device_busy", struct{}{})
var mobileLocalNoDeviceKey = Define[struct{}]("guard.mobile_local_no_device", struct{}{})
var mobileLocalLaunchFirstKey = Define[struct{}]("guard.mobile_local_launch_first", struct{}{})
var mobileLocalOtherAppKey = Define[struct{}]("guard.mobile_local_other_app", struct{}{})
var mobileLocalSessionsUnknownKey = Define[struct{}]("guard.mobile_local_sessions_unknown", struct{}{})
var mobileLocalFrontUnknownKey = Define[struct{}]("guard.mobile_local_front_unknown", struct{}{})
var mobileLocalSystemPromptKey = Define[struct{}]("guard.mobile_local_system_prompt", struct{}{})
var mobileLocalDeviceSharedKey = Define[struct{}]("guard.mobile_local_device_shared", struct{}{})
var mobileLocalDevicesLostKey = Define[struct{}]("guard.mobile_local_devices_lost", struct{}{})
var mobileLocalDevicesOffKey = Define[struct{}]("guard.mobile_local_devices_off", struct{}{})
var mobileSelectorMissingKey = Define[struct{}]("guard.mobile_selector_missing", struct{}{})
var mobileTapSelectorMissingKey = Define[struct{}]("guard.mobile_tap_selector_missing", struct{}{})

type mobileLaunchNoPackageInput struct{ Env string }

var mobileLaunchNoPackageKey = Define("guard.mobile_launch_no_package", mobileLaunchNoPackageInput{Env: "stage"})

type mobileWaitForTimeoutInput struct {
	Describe       string
	TimeoutSeconds int
}

var mobileWaitForTimeoutKey = Define("tool_results.mobile_wait_for_timeout", mobileWaitForTimeoutInput{Describe: "text \"Save\"", TimeoutSeconds: 10})

type mobileScreenshotTooLargeInput struct{ Bytes int }

var mobileScreenshotTooLargeKey = Define("tool_results.mobile_screenshot_too_large", mobileScreenshotTooLargeInput{Bytes: 2000000})

var mobileLaunchHoldDeviceKey = Define[struct{}]("tool_results.mobile_launch_hold_device", struct{}{})

// MobileNotConfiguredText is what every mobile_* tool says when no operator
// has attached a device to this build.
func MobileNotConfiguredText() string { return Text(mobileNotConfiguredKey) }

// MobileDeviceBusyContent is the ResourceBlock content handed back instead of
// a tool error when the shared test device is already leased to another run.
func MobileDeviceBusyContent() string { return Text(mobileDeviceBusyKey) }

// MobileLocalDeviceBusyText is MobileDeviceBusyContent for a run on the
// member's own computer, where nothing parks the task.
func MobileLocalDeviceBusyText() string { return Text(mobileLocalDeviceBusyKey) }

// MobileLocalNoDeviceText is for a computer with no device running that the
// run's app fits.
func MobileLocalNoDeviceText() string { return Text(mobileLocalNoDeviceKey) }

// MobileLocalLaunchFirstText is for a call before the run has its own app open.
func MobileLocalLaunchFirstText() string { return Text(mobileLocalLaunchFirstKey) }

// MobileLocalOtherAppText is for a call while another app is in front.
func MobileLocalOtherAppText() string { return Text(mobileLocalOtherAppKey) }

// MobileLocalSessionsUnknownText is for an Appium that does not say who uses
// what.
func MobileLocalSessionsUnknownText() string { return Text(mobileLocalSessionsUnknownKey) }

// MobileLocalFrontUnknownText is for a device that does not say what is in front.
func MobileLocalFrontUnknownText() string { return Text(mobileLocalFrontUnknownKey) }

// MobileLocalSystemPromptText is for a call a system prompt does not get.
func MobileLocalSystemPromptText() string { return Text(mobileLocalSystemPromptKey) }

// MobileLocalDeviceSharedText is for a device with an app another company's run
// opened.
func MobileLocalDeviceSharedText() string { return Text(mobileLocalDeviceSharedKey) }

// MobileLocalDevicesLostText is for a computer whose record of what its runs
// opened cannot be read.
func MobileLocalDevicesLostText() string { return Text(mobileLocalDevicesLostKey) }

// MobileLocalDevicesOffText is why a QA run on a computer whose person did not
// allow its devices leaves the looking to a person.
func MobileLocalDevicesOffText() string { return Text(mobileLocalDevicesOffKey) }

// MobileSelectorMissingText is what a mobile_* tool says when a selector
// argument (text/resource_id/content_desc/xpath) is required and none of them
// were given.
func MobileSelectorMissingText() string { return Text(mobileSelectorMissingKey) }

// MobileTapSelectorMissingText is mobile_tap's own version of
// MobileSelectorMissingText: a tap may also give raw coordinates, so it names
// that fourth way out too.
func MobileTapSelectorMissingText() string { return Text(mobileTapSelectorMissingKey) }

// MobileLaunchNoPackageText explains that a deploy target has no app package
// recorded for mobile_launch_app to install.
func MobileLaunchNoPackageText(env string) string {
	return mobileLaunchNoPackageKey.Render(mobileLaunchNoPackageInput{Env: env})
}

// MobileWaitForTimeoutText is mobile_wait_for's refusal once its deadline
// passes without the selector appearing.
func MobileWaitForTimeoutText(describe string, timeoutSeconds int) string {
	return mobileWaitForTimeoutKey.Render(mobileWaitForTimeoutInput{Describe: describe, TimeoutSeconds: timeoutSeconds})
}

// MobileScreenshotTooLargeText is mobile_screenshot's refusal when the device
// answered with more bytes than the model context should carry.
func MobileScreenshotTooLargeText(bytes int) string {
	return mobileScreenshotTooLargeKey.Render(mobileScreenshotTooLargeInput{Bytes: bytes})
}

// MobileLaunchHoldDeviceNote is appended to a successful mobile_launch_app
// result, reminding the agent it now holds an exclusive lease on the device.
func MobileLaunchHoldDeviceNote() string { return Text(mobileLaunchHoldDeviceKey) }

type mobileHubUnavailableInput struct{ Detail string }

var mobileHubUnavailableKey = Define("guard.mobile_hub_unavailable", mobileHubUnavailableInput{
	Detail: "appium exited before it answered on http://127.0.0.1:4723 (exit status 1)",
})

// MobileHubUnavailableText is what every mobile_* tool says when the Appium
// hub this server starts on demand would not start; detail is why.
func MobileHubUnavailableText(detail string) string {
	return mobileHubUnavailableKey.Render(mobileHubUnavailableInput{Detail: detail})
}
