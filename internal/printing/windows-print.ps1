# Windows 只通过 GDI 驱动提交当前任务目录中的页面。
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
Add-Type -AssemblyName System.Drawing
if ($env:BP_OPERATION -in @('list','status')) {
  # 空闲是后台队列状态。某些驱动离线时也返回空闲，只有设备证据充分时显示在线。
  $states = @{}
  if ($env:BP_OPERATION -eq 'status') {
    try {
      $devices = @(Get-CimInstance Win32_Printer -OperationTimeoutSec 2 -ErrorAction Stop)
      foreach ($device in $devices) {
        $state = 'unknown'
        if ($device.WorkOffline -or $device.PrinterStatus -eq 7 -or $device.ExtendedPrinterStatus -eq 7) { $state = 'offline' }
        elseif ($device.PrinterStatus -eq 5 -or $device.ExtendedPrinterStatus -eq 5) { $state = 'online' } # 设备预热
        elseif ($device.PNPDeviceID -like 'USBPRINT\*') {
          $present = Get-PnpDevice -PresentOnly -InstanceId $device.PNPDeviceID -ErrorAction SilentlyContinue
          if ($present -and $present.Status -eq 'OK') { $state = 'online' }
        }
        $states[$device.Name] = $state
      }
    } catch { } # 查询权限或驱动不支持时仍返回已安装的打印机。
  }
  $rows = @(foreach ($name in [Drawing.Printing.PrinterSettings]::InstalledPrinters) {
    @{id=$name; name=$name; status=$states[$name]}
  })
  ConvertTo-Json -Compress -InputObject $rows
  return
}
$settings = New-Object Drawing.Printing.PrinterSettings
$settings.PrinterName = $env:BP_PRINTER
if (!$settings.IsValid) { throw 'Selected printer is unavailable' }
if ($env:BP_OPERATION -eq 'dpi') {
  # 驱动的预设分辨率有时用负数枚举表示，测量画布返回实际 DPI。
  $dpi = 0
  try {
    $graphics = $settings.CreateMeasurementGraphics()
    try { $dpi = [Math]::Min($graphics.DpiX,$graphics.DpiY) } finally { $graphics.Dispose() }
  } catch { } # 读取分辨率失败时由 Go 渲染器回退。
  $dpi.ToString([Globalization.CultureInfo]::InvariantCulture)
  return
}
if ($env:BP_OPERATION -ne 'print') { throw 'Unknown operation' }

# 合成、裁切和渲染均已在提交前完成。副本复用同一张页面图片。
# 只读共享拒绝删除清单。助手若在打印中崩溃，重启清理会等待此子进程结束。
$manifestLease = [IO.File]::OpenRead($env:BP_DOCUMENT)
$layout = Get-Content -Raw -LiteralPath $env:BP_DOCUMENT | ConvertFrom-Json
$directory = [IO.Path]::GetDirectoryName($env:BP_DOCUMENT)
$doc = New-Object Drawing.Printing.PrintDocument
$doc.PrinterSettings = $settings
$doc.PrinterSettings.Copies = 1
# 与栅格使用同一份清单。驱动的表单单位为百分之一英寸，标准纸优先复用驱动表单 ID。
$width = [int][Math]::Round($layout.width / 0.254)
$height = [int][Math]::Round($layout.height / 0.254)
$form = $null
$landscape = $false
foreach ($paper in $settings.PaperSizes) {
  # .NET 表单尺寸取整到百分之一英寸；同一规格的两个来源可能相差一个单位。
  if ([Math]::Abs($paper.Width - $width) -le 1 -and [Math]::Abs($paper.Height - $height) -le 1) {
    $form = $paper
    $landscape = $false
    break
  }
  if ([Math]::Abs($paper.Width - $height) -le 1 -and [Math]::Abs($paper.Height - $width) -le 1) {
    $form = $paper
    $landscape = $true
  }
}
if (!$form) {
  $form = [Drawing.Printing.PaperSize]::new('Beatsprinter', $width, $height)
}
$doc.DefaultPageSettings.PaperSize = $form
$doc.DefaultPageSettings.Landscape = $landscape
$doc.DocumentName = if ($env:BP_SPOOL_TITLE) { $env:BP_SPOOL_TITLE } else { 'Beatsprinter' }
$doc.PrintController = New-Object Drawing.Printing.StandardPrintController
$script:pageIndex = 0
$total = $layout.pages * [int]$env:BP_COPIES
$doc.add_PrintPage({
  param($sender,$event)
  $index = $script:pageIndex % $layout.pages
  $image = [Drawing.Image]::FromFile([IO.Path]::Combine($directory,"page-$index.png"))
  try {
    $event.Graphics.PageUnit = [Drawing.GraphicsUnit]::Inch
    # 以合成页的物理尺寸定位，抵消 GDI 硬边距，像素密度不参与页面缩放。
    $rect = [Drawing.RectangleF]::new(-($event.PageSettings.HardMarginX/100),-($event.PageSettings.HardMarginY/100),($layout.width/25.4),($layout.height/25.4))
    $event.Graphics.DrawImage($image,$rect)
  } finally { $image.Dispose() }
  $script:pageIndex++
  $event.HasMorePages = $script:pageIndex -lt $total
})
try {
  $doc.Print()
  [Console]::Out.WriteLine('BEATSPRINTER_SUBMITTED_V1')
  [Console]::Out.Flush()
} finally { $doc.Dispose(); $manifestLease.Dispose() }
