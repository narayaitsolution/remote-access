package main

import (
	"os"

	"golang.org/x/sys/windows"
)

func localPlaces() []LocalPlace {
	places := make([]LocalPlace, 0, 12)
	for _, f := range []struct {
		id, name string
		folder   *windows.KNOWNFOLDERID
	}{
		{"home", "Home", windows.FOLDERID_Profile},
		{"desktop", "Desktop", windows.FOLDERID_Desktop},
		{"documents", "Documents", windows.FOLDERID_Documents},
		{"downloads", "Downloads", windows.FOLDERID_Downloads},
		{"pictures", "Pictures", windows.FOLDERID_Pictures},
	} {
		p, err := windows.KnownFolderPath(f.folder, 0)
		if err == nil {
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				places = append(places, LocalPlace{f.id, f.name, localPath(p)})
			}
		}
	}
	drives, _ := windows.GetLogicalDrives()
	for i := range 26 {
		if drives&(1<<i) == 0 {
			continue
		}
		drive := string(rune('A'+i)) + ":"
		name, root := drive, drive+`\`
		ptr, err := windows.UTF16PtrFromString(root)
		if err == nil && windows.GetDriveType(ptr) == windows.DRIVE_FIXED {
			var label [261]uint16
			if err := windows.GetVolumeInformation(ptr, &label[0], uint32(len(label)), nil, nil, nil, nil, 0); err == nil && label[0] != 0 {
				name += " " + windows.UTF16ToString(label[:])
			}
		}
		places = append(places, LocalPlace{"drive", name, "/" + drive + "/"})
	}
	return places
}
