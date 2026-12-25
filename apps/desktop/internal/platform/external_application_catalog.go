package platform

// Availability requires a desktop installation; a CLI alone is insufficient.
type externalApplicationDefinition struct {
	ID, Label, Category                                    string
	Commands, WindowsExecutables, MacBundleNames, BaseArgs []string
}

// Commands lists the names of desktop launchers on Linux, with those of the
// applications' Snap packages.
var externalApplicationDefinitions = []externalApplicationDefinition{
	{ID: "cursor", Label: "Cursor", Category: "editor", Commands: []string{"cursor"}, MacBundleNames: []string{"Cursor.app"}, WindowsExecutables: []string{"Cursor.exe"}},
	{ID: "trae", Label: "Trae", Category: "editor", Commands: []string{"trae"}, MacBundleNames: []string{"Trae.app"}, WindowsExecutables: []string{"Trae.exe"}},
	{ID: "kiro", Label: "Kiro", Category: "editor", Commands: []string{"kiro"}, MacBundleNames: []string{"Kiro.app"}, WindowsExecutables: []string{"Kiro.exe"}, BaseArgs: []string{"ide"}},
	{ID: "vscode", Label: "VS Code", Category: "editor", Commands: []string{"code"}, MacBundleNames: []string{"Visual Studio Code.app"}, WindowsExecutables: []string{"Code.exe"}},
	{ID: "vscode-insiders", Label: "VS Code Insiders", Category: "editor", Commands: []string{"code-insiders"}, MacBundleNames: []string{"Visual Studio Code - Insiders.app"}, WindowsExecutables: []string{"Code - Insiders.exe"}},
	{ID: "vscodium", Label: "VSCodium", Category: "editor", Commands: []string{"codium"}, MacBundleNames: []string{"VSCodium.app"}, WindowsExecutables: []string{"VSCodium.exe"}},
	{ID: "zed", Label: "Zed", Category: "editor", Commands: []string{"zed", "zeditor"}, MacBundleNames: []string{"Zed.app"}, WindowsExecutables: []string{"zed.exe"}},
	{ID: "android-studio", Label: "Android Studio", Category: "ide", Commands: []string{"studio", "android-studio"}, MacBundleNames: []string{"Android Studio.app", "Android Studio Preview.app"}, WindowsExecutables: []string{"studio64.exe", "studio.exe"}},
	{ID: "xcode", Label: "Xcode", Category: "ide", Commands: []string{"xed"}, MacBundleNames: []string{"Xcode.app", "Xcode-beta.app"}},
	{ID: "warp", Label: "Warp", Category: "terminal", Commands: []string{}, MacBundleNames: []string{"Warp.app"}},
	{ID: "terminal", Label: "Terminal", Category: "terminal", Commands: []string{}, MacBundleNames: []string{"Terminal.app"}},
	{ID: "antigravity", Label: "Antigravity", Category: "editor", Commands: []string{"antigravity"}, MacBundleNames: []string{"Antigravity.app"}, WindowsExecutables: []string{"Antigravity.exe"}},
	{ID: "idea", Label: "IntelliJ IDEA", Category: "ide", Commands: []string{"idea", "intellij-idea-ultimate", "intellij-idea-community"}, MacBundleNames: []string{"IntelliJ IDEA.app", "IntelliJ IDEA CE.app"}, WindowsExecutables: []string{"idea64.exe", "idea.exe"}},
	{ID: "aqua", Label: "Aqua", Category: "ide", Commands: []string{"aqua"}, MacBundleNames: []string{"Aqua.app"}, WindowsExecutables: []string{"aqua64.exe", "aqua.exe"}},
	{ID: "clion", Label: "CLion", Category: "ide", Commands: []string{"clion"}, MacBundleNames: []string{"CLion.app"}, WindowsExecutables: []string{"clion64.exe", "clion.exe"}},
	{ID: "datagrip", Label: "DataGrip", Category: "ide", Commands: []string{"datagrip"}, MacBundleNames: []string{"DataGrip.app"}, WindowsExecutables: []string{"datagrip64.exe", "datagrip.exe"}},
	{ID: "dataspell", Label: "DataSpell", Category: "ide", Commands: []string{"dataspell"}, MacBundleNames: []string{"DataSpell.app"}, WindowsExecutables: []string{"dataspell64.exe", "dataspell.exe"}},
	{ID: "goland", Label: "GoLand", Category: "ide", Commands: []string{"goland"}, MacBundleNames: []string{"GoLand.app"}, WindowsExecutables: []string{"goland64.exe", "goland.exe"}},
	{ID: "phpstorm", Label: "PhpStorm", Category: "ide", Commands: []string{"phpstorm"}, MacBundleNames: []string{"PhpStorm.app"}, WindowsExecutables: []string{"phpstorm64.exe", "phpstorm.exe"}},
	{ID: "pycharm", Label: "PyCharm", Category: "ide", Commands: []string{"pycharm", "pycharm-professional", "pycharm-community"}, MacBundleNames: []string{"PyCharm.app", "PyCharm CE.app"}, WindowsExecutables: []string{"pycharm64.exe", "pycharm.exe"}},
	{ID: "rider", Label: "Rider", Category: "ide", Commands: []string{"rider"}, MacBundleNames: []string{"Rider.app"}, WindowsExecutables: []string{"rider64.exe", "rider.exe"}},
	{ID: "rubymine", Label: "RubyMine", Category: "ide", Commands: []string{"rubymine"}, MacBundleNames: []string{"RubyMine.app"}, WindowsExecutables: []string{"rubymine64.exe", "rubymine.exe"}},
	{ID: "rustrover", Label: "RustRover", Category: "ide", Commands: []string{"rustrover"}, MacBundleNames: []string{"RustRover.app"}, WindowsExecutables: []string{"rustrover64.exe", "rustrover.exe"}},
	{ID: "webstorm", Label: "WebStorm", Category: "ide", Commands: []string{"webstorm"}, MacBundleNames: []string{"WebStorm.app"}, WindowsExecutables: []string{"webstorm64.exe", "webstorm.exe"}},
	{ID: "file-manager", Label: "File Manager", Category: "file-manager", Commands: []string{}, MacBundleNames: []string{"Finder.app"}, WindowsExecutables: []string{"explorer.exe"}},
}
