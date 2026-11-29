$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
$through = [uint64]::Parse($env:BP_THROUGH, [cultureinfo]::InvariantCulture)
$prefix = 'Beatsprinter-' + $env:BP_INSTANCE + '-'

function Write-Problem([string]$message) {
  [Console]::Out.WriteLine((ConvertTo-Json -Compress -InputObject @{problems=@($message)}))
}

function Test-ActiveJob($job) {
  # JOB_STATUS_DELETING、PRINTED、DELETED、COMPLETE、RETAINED 都已越过可取消阶段。
  return (([uint32]$job.JobStatus -band (4+128+256+4096+8192)) -eq 0)
}

function Test-OwnedTitle([string]$title) {
  if (!$title.StartsWith($prefix, [StringComparison]::Ordinal)) { return $false }
  $suffix = $title.Substring($prefix.Length)
  [uint64]$seq = 0
  return ([uint64]::TryParse($suffix, [Globalization.NumberStyles]::None, [cultureinfo]::InvariantCulture, [ref]$seq) -and
    $seq -gt 0 -and $seq -le $through -and $suffix.Equals($seq.ToString([cultureinfo]::InvariantCulture), [StringComparison]::Ordinal))
}

# Get-Printer 只列本机安装的队列及连接。后续传队列对象，不对打印机名称执行通配符匹配。
foreach ($printer in @(Get-Printer -ErrorAction Stop)) {
  try { $jobs = @(Get-PrintJob -PrinterObject $printer -ErrorAction Stop) }
  catch { Write-Problem ("无法读取队列 {0}：{1}" -f $printer.Name,$_.Exception.Message); continue }
  $legacy = 0
  foreach ($job in $jobs) {
    if (!(Test-ActiveJob $job)) { continue }
    if ($job.DocumentName -ceq 'Beatsprinter') { $legacy++; continue }
    if (!(Test-OwnedTitle $job.DocumentName)) { continue }
    try {
      $current = Get-PrintJob -PrinterObject $printer -ID $job.ID -ErrorAction Stop
      if (!$current -or ![string]::Equals($current.DocumentName, $job.DocumentName, [StringComparison]::Ordinal) -or !(Test-ActiveJob $current)) { continue }
      Remove-PrintJob -InputObject $current -Confirm:$false -ErrorAction Stop
      [Console]::Out.WriteLine('{"canceled":1}')
    } catch {
      # 作业可能恰好完成；只有成功重新枚举并证实已消失、已完成或 ID 已换单时才忽略错误。
      $reason = $_.Exception.Message
      try {
        $stillActive = @(Get-PrintJob -PrinterObject $printer -ErrorAction Stop | Where-Object {
          $_.ID -eq $job.ID -and [string]::Equals($_.DocumentName, $job.DocumentName, [StringComparison]::Ordinal) -and (Test-ActiveJob $_)
        })
        if ($stillActive.Count -eq 0) { continue }
      } catch { $reason += ' / ' + $_.Exception.Message }
      Write-Problem ("队列 {0} 的任务 {1} 取消失败：{2}" -f $printer.Name,$job.ID,$reason)
    }
  }
  if ($legacy -gt 0) {
    Write-Problem ("队列 {0} 中有 {1} 个旧式 Beatsprinter 标题的任务，无法核实归属，已保留。" -f $printer.Name,$legacy)
  }
}
