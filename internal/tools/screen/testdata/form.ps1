# A window with what programs have. It writes what happens to a file.
param([string]$Log)
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
[Windows.Forms.Application]::EnableVisualStyles()
function Note($what) { Add-Content -LiteralPath $Log -Value $what -Encoding UTF8 }
function Put($type, $name, $top, $set = @{}) {
  $c = New-Object "Windows.Forms.$type"
  $c.AccessibleName = $name; $c.Left = 20; $c.Top = $top; $c.Width = 300
  foreach ($k in $set.Keys) { $c.$k = $set[$k] }
  $form.Controls.Add($c); $c
}
$form = New-Object Windows.Forms.Form
$form.Text = 'Order of Ana'; $form.Width = 400; $form.Height = 520; $form.StartPosition = 'CenterScreen'
$city = Put TextBox 'City' 20 @{ Text = 'Lisboa' }
$pass = Put TextBox 'Secret word' 60 @{ Text = 'correct horse'; UseSystemPasswordChar = $true }
$fast = Put CheckBox 'Fast delivery' 100 @{ Text = 'Fast delivery' }
$late = Put Button 'Later' 140 @{ Text = 'Later'; Enabled = $false }
$save = Put Button 'Save' 180 @{ Text = 'Save' }
$change = Put Button 'Change' 220 @{ Text = 'Change' }
$list = Put ListBox 'Rows' 260 @{ Height = 100 }
1..100 | ForEach-Object { [void]$list.Items.Add("row $_") }
$paper = Put Label 'Paper' 380 @{ Text = 'Paper'; BackColor = 'Yellow'; Height = 60 }
$menu = New-Object Windows.Forms.ContextMenuStrip
[void]$menu.Items.Add('Clear everything', $null, { Note 'cleared' })
$paper.ContextMenuStrip = $menu
$paper.Add_DoubleClick({ Note 'double' })
$save.Add_Click({
  Note "saved $($city.Text) $($fast.Checked)"
  [void][Windows.Forms.MessageBox]::Show($form, 'All is saved', 'Done')
  Note 'closed the message'
})
$change.Add_Click({ $save.Text = 'Delete'; $save.AccessibleName = 'Delete' })
[void]$form.ShowDialog()
