package gateway

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

func init() {
	localProjectVolume = windowsProjectVolume
}

func windowsProjectVolume(root string) bool {
	volume := filepath.VolumeName(root)
	if len(volume) != 2 || volume[1] != ':' {
		return false
	}
	switch windows.GetDriveType(windows.StringToUTF16Ptr(volume + `\`)) {
	case windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_RAMDISK:
	default:
		return false
	}
	// A known folder can be redirected to another drive or to OneDrive. Only
	// the collection itself is excluded; projects inside it are still valid.
	for _, id := range []*windows.KNOWNFOLDERID{windows.FOLDERID_Desktop, windows.FOLDERID_PublicDesktop,
		windows.FOLDERID_Documents, windows.FOLDERID_Downloads, windows.FOLDERID_Public} {
		folder, err := windows.KnownFolderPath(id, 0)
		if err != nil {
			continue
		}
		if canonical, err := filepath.EvalSymlinks(folder); err == nil && sameProjectPath(root, canonical) {
			return false
		}
	}
	return true
}
