# Run on Windows: powershell -File scripts/generate-windows-icons.ps1
# Export Windows ICOs from the shared artwork without the macOS-style outer inset.
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Drawing

$assets = Join-Path $PSScriptRoot '../apps/desktop/assets'
# Include the Windows taskbar targets at 100%-400% display scaling as well
# as title-bar, Start and Explorer sizes. Windows selects the closest frame.
# https://learn.microsoft.com/windows/apps/design/iconography/app-icon-construction
$sizes = @(16, 20, 24, 30, 32, 36, 40, 48, 60, 64, 72, 80, 96, 128, 256)

foreach ($name in @('Hearth', 'Hearth-dark')) {
    $source = [System.Drawing.Bitmap]::new((Join-Path $assets "$name.png"))
    try {
        # Both 1024px source exports have their tile at [100, 924). Keep a
        # two-pixel source bleed for its antialiased edge, excluding outer space.
        if ($source.Width -ne 1024 -or $source.Height -ne 1024) {
            throw "Recheck the artwork bounds for $name before exporting."
        }
        $crop = [System.Drawing.RectangleF]::new(98, 98, 828, 828)
        $frames = @()
        foreach ($size in $sizes) {
            $bitmap = [System.Drawing.Bitmap]::new($size, $size)
            $graphics = [System.Drawing.Graphics]::FromImage($bitmap)
            $stream = [System.IO.MemoryStream]::new()
            try {
                $graphics.Clear([System.Drawing.Color]::Transparent)
                $graphics.CompositingMode = [System.Drawing.Drawing2D.CompositingMode]::SourceCopy
                $graphics.InterpolationMode = [System.Drawing.Drawing2D.InterpolationMode]::HighQualityBicubic
                $graphics.PixelOffsetMode = [System.Drawing.Drawing2D.PixelOffsetMode]::HighQuality
                # The source crop already retains the antialiased edge. Fill the
                # target canvas without adding another transparent inset; even
                # one pixel per side noticeably shrinks a 24px taskbar icon.
                $target = [System.Drawing.RectangleF]::new(0, 0, $size, $size)
                $graphics.DrawImage($source, $target, $crop, [System.Drawing.GraphicsUnit]::Pixel)
                $bitmap.Save($stream, [System.Drawing.Imaging.ImageFormat]::Png)
                $frames += ,($stream.ToArray())
            } finally {
                $stream.Dispose()
                $graphics.Dispose()
                $bitmap.Dispose()
            }
        }

        # ICO directory followed by one lossless RGBA PNG per target size.
        $output = [System.IO.MemoryStream]::new()
        $writer = [System.IO.BinaryWriter]::new($output)
        try {
            $writer.Write([uint16]0)
            $writer.Write([uint16]1)
            $writer.Write([uint16]$sizes.Count)
            $offset = 6 + 16 * $sizes.Count
            for ($i = 0; $i -lt $sizes.Count; $i++) {
                $dimension = $sizes[$i] % 256
                $writer.Write([byte]$dimension)
                $writer.Write([byte]$dimension)
                $writer.Write([byte]0)
                $writer.Write([byte]0)
                $writer.Write([uint16]1)
                $writer.Write([uint16]32)
                $writer.Write([uint32]$frames[$i].Length)
                $writer.Write([uint32]$offset)
                $offset += $frames[$i].Length
            }
            foreach ($frame in $frames) { $writer.Write([byte[]]$frame) }
            [System.IO.File]::WriteAllBytes((Join-Path $assets "$name.ico"), $output.ToArray())
            Write-Output "Generated $name.ico ($($sizes -join ', ') px)"
        } finally {
            $writer.Dispose()
            $output.Dispose()
        }
    } finally {
        $source.Dispose()
    }
}
