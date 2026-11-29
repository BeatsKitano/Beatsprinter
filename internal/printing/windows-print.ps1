# Windows 10/11 自带 WinRT PDF 解码和 GDI 打印。仅在最终输出到此平台时按设备分辨率绘制。
$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
Add-Type -AssemblyName System.Drawing
if ($env:BP_OPERATION -eq 'list') {
  ConvertTo-Json -Compress -InputObject @([Drawing.Printing.PrinterSettings]::InstalledPrinters)
  return
}
$settings = New-Object Drawing.Printing.PrinterSettings
$settings.PrinterName = $env:BP_PRINTER
if (!$settings.IsValid) { throw 'Selected printer is unavailable' }
if ($env:BP_OPERATION -eq 'media') {
  $s = $settings.DefaultPageSettings
  $w = $s.PaperSize.Width * 0.254
  $h = $s.PaperSize.Height * 0.254
  if ($s.Landscape) { $w,$h = $h,$w }
  @{width=$w;height=$h} | ConvertTo-Json -Compress
  return
}
if ($env:BP_OPERATION -ne 'print') { throw 'Unknown operation' }

# WinRT 异步操作先转换为 Task；打印回调结束前确保每页的内存流和图像均已释放。
Add-Type -AssemblyName System.Runtime.WindowsRuntime
$null = [Windows.Storage.StorageFile,Windows.Storage,ContentType=WindowsRuntime]
$null = [Windows.Data.Pdf.PdfDocument,Windows.Data.Pdf,ContentType=WindowsRuntime]
$null = [Windows.Data.Pdf.PdfPageRenderOptions,Windows.Data.Pdf,ContentType=WindowsRuntime]
$null = [Windows.Storage.Streams.InMemoryRandomAccessStream,Windows.Storage.Streams,ContentType=WindowsRuntime]
$methods = [System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object { $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 }
$generic = $methods | Where-Object { $_.IsGenericMethod -and $_.GetGenericArguments().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1' } | Select-Object -First 1
$action = $methods | Where-Object { !$_.IsGenericMethod -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncAction' } | Select-Object -First 1
function Await-Result($operation, $type) {
  $task = $generic.MakeGenericMethod($type).Invoke($null,@($operation))
  return $task.GetAwaiter().GetResult()
}
$file = Await-Result ([Windows.Storage.StorageFile]::GetFileFromPathAsync($env:BP_DOCUMENT)) ([Windows.Storage.StorageFile])
$pdf = Await-Result ([Windows.Data.Pdf.PdfDocument]::LoadFromFileAsync($file)) ([Windows.Data.Pdf.PdfDocument])
$doc = New-Object Drawing.Printing.PrintDocument
$doc.PrinterSettings = $settings
$doc.PrinterSettings.Copies = 1
# 仅驱动未提供纸型时为本单设置模板尺寸，单位为百分之一英寸。
if ($env:BP_TEMPLATE_WIDTH -and $env:BP_TEMPLATE_HEIGHT) {
  $doc.DefaultPageSettings.Landscape = $false
  $doc.DefaultPageSettings.PaperSize = [Drawing.Printing.PaperSize]::new('Beatsprinter',[int]$env:BP_TEMPLATE_WIDTH,[int]$env:BP_TEMPLATE_HEIGHT)
}
$doc.DocumentName = 'Beatsprinter'
$doc.PrintController = New-Object Drawing.Printing.StandardPrintController
$script:pageIndex = 0
$total = $pdf.PageCount * [int]$env:BP_COPIES
$doc.add_PrintPage({
  param($sender,$event)
  $page = $pdf.GetPage([uint32]($script:pageIndex % $pdf.PageCount))
  $stream = [Windows.Storage.Streams.InMemoryRandomAccessStream]::new()
  try {
    # WinRT 页面使用 1/96 英寸。限制中间图像内存，同时保留小标签的驱动 DPI。
    $dpi = [Math]::Min(600.0, [Math]::Min($event.Graphics.DpiX,$event.Graphics.DpiY))
    $dpi = [Math]::Min($dpi,96.0*[Math]::Sqrt(24000000.0/($page.Size.Width*$page.Size.Height)))
    $options = [Windows.Data.Pdf.PdfPageRenderOptions]::new()
    $options.DestinationWidth = [uint32][Math]::Max(1,[Math]::Round($page.Size.Width*$dpi/96))
    $options.DestinationHeight = [uint32][Math]::Max(1,[Math]::Round($page.Size.Height*$dpi/96))
    $task = $action.Invoke($null,@($page.RenderToStreamAsync($stream,$options)))
    $task.GetAwaiter().GetResult()
    $stream.Seek(0)
    $inputStream = [System.IO.WindowsRuntimeStreamExtensions]::AsStreamForRead($stream)
    $img = [Drawing.Image]::FromStream($inputStream)
    try {
      $event.Graphics.PageUnit = [Drawing.GraphicsUnit]::Inch
      $rect = [Drawing.RectangleF]::new(-($event.PageSettings.HardMarginX/100),-($event.PageSettings.HardMarginY/100),($page.Size.Width/96),($page.Size.Height/96))
      $event.Graphics.DrawImage($img,$rect)
    } finally { $img.Dispose(); $inputStream.Dispose() }
  } finally { $page.Dispose(); $stream.Dispose() }
  $script:pageIndex++
  $event.HasMorePages = $script:pageIndex -lt $total
})
try { $doc.Print() } finally { $doc.Dispose() }
