# Speaks what comes in the standard input into the file JARVIS_AUDIO, or lists the voices without it.
# The text of the conversation is only data here: it never becomes part of a script.
$ErrorActionPreference = 'Stop'
$utf8 = New-Object System.Text.UTF8Encoding $false
[Console]::InputEncoding = $utf8
[Console]::OutputEncoding = $utf8

# The voices of the settings of Windows. The older interface below does not see the good ones.
$type = $null
try {
    Add-Type -AssemblyName System.Runtime.WindowsRuntime
    $type = [Windows.Media.SpeechSynthesis.SpeechSynthesizer, Windows.Media.SpeechSynthesis, ContentType = WindowsRuntime]
    $voices = @($type::AllVoices)
    if ($voices.Count -eq 0) { $type = $null }
} catch { $type = $null }

if ($type) {
    if (-not $env:JARVIS_AUDIO) {
        $voices | ForEach-Object { '{0}|{1}|{2}' -f $_.DisplayName, $_.Language, $_.Gender }
        exit 0
    }
    $speaker = New-Object Windows.Media.SpeechSynthesis.SpeechSynthesizer
    if ($env:JARVIS_VOICE) {
        $chosen = @($voices | Where-Object { $_.DisplayName -eq $env:JARVIS_VOICE })
        if ($chosen.Count -eq 0) { throw "there is no voice named $env:JARVIS_VOICE" }
        $speaker.Voice = $chosen[0]
    }
    $work = $speaker.SynthesizeTextToStreamAsync([Console]::In.ReadToEnd())
    $stream = [Windows.Media.SpeechSynthesis.SpeechSynthesisStream, Windows.Media.SpeechSynthesis, ContentType = WindowsRuntime]
    $wait = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object {
        $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -match '^IAsyncOperation.1$'
    } | Select-Object -First 1
    $task = $wait.MakeGenericMethod($stream).Invoke($null, @($work))
    $task.Wait()
    $sound = [System.IO.WindowsRuntimeStreamExtensions]::AsStreamForRead($task.Result)
    $file = [System.IO.File]::Create($env:JARVIS_AUDIO)
    $sound.CopyTo($file)
    $file.Close()
    exit 0
}

Add-Type -AssemblyName System.Speech
$speaker = New-Object System.Speech.Synthesis.SpeechSynthesizer
if (-not $env:JARVIS_AUDIO) {
    $speaker.GetInstalledVoices() | ForEach-Object { '{0}|{1}|{2}' -f $_.VoiceInfo.Name, $_.VoiceInfo.Culture, $_.VoiceInfo.Gender }
    exit 0
}
if ($env:JARVIS_VOICE) { $speaker.SelectVoice($env:JARVIS_VOICE) }
$speaker.SetOutputToWaveFile($env:JARVIS_AUDIO)
$speaker.Speak([Console]::In.ReadToEnd())
$speaker.Dispose()
