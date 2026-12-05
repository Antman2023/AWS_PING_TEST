$ErrorActionPreference = 'Stop'

# Request the Chromium accessibility tree so UI Automation can query the WebView.
$env:WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS = '--force-renderer-accessibility'
Add-Type -AssemblyName UIAutomationClient, UIAutomationTypes

$executable = Resolve-Path './release/AWS_PING_TEST_GUI_windows_x64.exe'
$app = Start-Process -FilePath $executable.Path -PassThru
try {
    $addressFamily = [System.Windows.Automation.PropertyCondition]::new(
        [System.Windows.Automation.AutomationElement]::NameProperty,
        '地址族'
    )
    $timer = [System.Diagnostics.Stopwatch]::StartNew()
    while ($timer.Elapsed.TotalSeconds -lt 35) {
        $app.Refresh()
        if ($app.HasExited) {
            throw "AWS Ping Test exited before the interface was ready (exit code $($app.ExitCode))."
        }
        if ($app.MainWindowHandle -ne [IntPtr]::Zero -and $app.MainWindowTitle -eq 'AWS Ping Test') {
            try {
                $window = [System.Windows.Automation.AutomationElement]::FromHandle($app.MainWindowHandle)
                $selector = $window.FindFirst([System.Windows.Automation.TreeScope]::Descendants, $addressFamily)
                if ($selector -and $selector.Current.IsEnabled -and
                    $selector.Current.ControlType -eq [System.Windows.Automation.ControlType]::ComboBox) {
                    Write-Host 'The Wails window loaded and its address-family selector is enabled.'
                    return
                }
            } catch [System.Windows.Automation.ElementNotAvailableException] {
                # The WebView can replace the accessibility tree during startup.
            }
        }
        Start-Sleep -Milliseconds 500
    }

    throw "The address-family selector did not become ready. Main window: '$($app.MainWindowTitle)'."
} finally {
    if (-not $app.HasExited) {
        Stop-Process -Id $app.Id
    }
    $app.Dispose()
}
