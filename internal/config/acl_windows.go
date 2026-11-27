//go:build windows

package config

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

var (
	advapi32                      = syscall.NewLazyDLL("advapi32.dll")
	procGetNamedSecurityInfoW     = advapi32.NewProc("GetNamedSecurityInfoW")
	procGetSecurityDescriptorDacl = advapi32.NewProc("GetSecurityDescriptorDacl")
	procGetAce                    = advapi32.NewProc("GetAce")
	procGetTokenInformation       = advapi32.NewProc("GetTokenInformation")
	procConvertSidToStringSidW    = advapi32.NewProc("ConvertSidToStringSidW")
)

const (
	seFileObject         = 1
	daclSecurityInfo     = 0x00000004
	ownerSecurityInfo    = 0x00000001
	accessAllowedACEType = 0
	aceInherited         = 0x10 // INHERITED_ACE: granted by the parent, not by us
	aceInheritOnly       = 0x08 // INHERIT_ONLY_ACE: grants nothing on this object

	// Access masks that let a principal read credentials or replace the files.
	rightsRead  = 0x00000001 | 0x00000008 | 0x00000080 | 0x80000000              // READ_DATA|READ_OWNER|READ_ATTRIBUTES|GENERIC_READ
	rightsWrite = 0x00000002 | 0x00000004 | 0x00000010 | 0x00000100 | 0x40000000 // WRITE_DATA|APPEND_DATA|WRITE_OWNER|WRITE_DAC|GENERIC_WRITE

	tokenUser = 1 // TokenUser
)

// hardLinkCount reports the link count through a real file handle, which is the
// only Windows API that exposes it: another hard link would otherwise read the
// credential file from outside the private tree.
func hardLinkCount(path string) (uint64, bool) {
	f, err := os.Open(path)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return 0, false
	}
	return uint64(info.NumberOfLinks), true
}

// aclACE is one parsed access-allowed entry.
type aclACE struct {
	sid       string
	mask      uint32
	inherit   bool
	inheritOn bool
}

// aclTrustedSIDs may hold rights on a per-user credential directory besides the
// owner: SYSTEM and BUILTIN\Administrators are trusted by the OS anyway.
var aclTrustedSIDs = map[string]bool{
	"S-1-5-18":     true, // NT AUTHORITY\SYSTEM
	"S-1-5-32-544": true, // BUILTIN\Administrators
}

// CheckPrivateDir verifies the owner and DACL of the credential directory,
// including inherited entries: a permissive parent is how a private directory
// silently stops being private.
func CheckPrivateDir(dir string) error {
	owner, aces, err := securityInfo(dir)
	if err != nil {
		return err
	}
	me, err := currentUserSID()
	if err != nil {
		return fmt.Errorf("config: identify current user: %w", err)
	}
	if owner != "" && owner != me && !aclTrustedSIDs[owner] {
		return fmt.Errorf("%w: %s is owned by %s, not the current user", errNotPrivate, dir, owner)
	}
	for _, a := range aces {
		if a.sid == me || aclTrustedSIDs[a.sid] || a.inheritOn {
			continue
		}
		if a.mask&(rightsRead|rightsWrite) == 0 {
			continue
		}
		return fmt.Errorf("%w: %s grants %s mask %#x", errNotPrivate, dir, a.sid, a.mask)
	}
	return nil
}

// securityInfo reads the owner SID and DACL of path.
func securityInfo(path string) (string, []aclACE, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return "", nil, err
	}
	var sd uintptr
	var dacl, ownerSID unsafe.Pointer
	r, _, callErr := procGetNamedSecurityInfoW.Call(uintptr(unsafe.Pointer(p)), seFileObject,
		uintptr(ownerSecurityInfo|daclSecurityInfo), uintptr(unsafe.Pointer(&ownerSID)), 0,
		uintptr(unsafe.Pointer(&dacl)), 0, uintptr(unsafe.Pointer(&sd)))
	if r != 0 {
		return "", nil, fmt.Errorf("config: read security of %s: %w", path, callErr)
	}
	defer syscall.LocalFree(syscall.Handle(sd))
	var owner string
	if ownerSID != nil {
		owner, _ = sidString(ownerSID)
	}
	if dacl == nil {
		// A null DACL grants everyone full control.
		return owner, []aclACE{{sid: "S-1-1-0", mask: rightsRead | rightsWrite}}, nil
	}
	var present, defaulted int32
	if r, _, _ := procGetSecurityDescriptorDacl.Call(sd, uintptr(unsafe.Pointer(&present)),
		uintptr(unsafe.Pointer(&dacl)), uintptr(unsafe.Pointer(&defaulted))); r == 0 {
		return "", nil, fmt.Errorf("config: read DACL of %s", path)
	}
	if present == 0 {
		return owner, []aclACE{{sid: "S-1-1-0", mask: rightsRead | rightsWrite}}, nil
	}
	return owner, parseACEs(dacl), nil
}

// parseACEs walks the ACL for access-allowed entries.
func parseACEs(acl unsafe.Pointer) []aclACE {
	// ACL: Revision(1) Sbz1(1) AclSize(2) AceCount(2) Sbz2(2), then the ACEs.
	hdr := (*[8]byte)(acl)
	count := int(uint16(hdr[4]) | uint16(hdr[5])<<8)
	out := make([]aclACE, 0, count)
	for i := range count {
		var ace unsafe.Pointer
		if r, _, _ := procGetAce.Call(uintptr(acl), uintptr(i), uintptr(unsafe.Pointer(&ace))); r == 0 {
			return out
		}
		// ACE: Type(1) Flags(1) Size(2) Mask(4) SID…
		raw := (*[8]byte)(ace)
		if raw[0] != accessAllowedACEType {
			continue
		}
		sid, _ := sidString(unsafe.Add(ace, 8))
		out = append(out, aclACE{
			sid:       sid,
			mask:      uint32(raw[4]) | uint32(raw[5])<<8 | uint32(raw[6])<<16 | uint32(raw[7])<<24,
			inherit:   raw[1]&aceInherited != 0,
			inheritOn: raw[1]&aceInheritOnly != 0,
		})
	}
	return out
}

// sidString renders a SID pointer as its string form.
func sidString(sid unsafe.Pointer) (string, error) {
	var s *uint16
	if r, _, err := procConvertSidToStringSidW.Call(uintptr(sid), uintptr(unsafe.Pointer(&s))); r == 0 {
		return "", err
	}
	defer syscall.LocalFree(syscall.Handle(unsafe.Pointer(s)))
	out := ""
	for p := unsafe.Pointer(s); *(*uint16)(p) != 0; p = unsafe.Add(p, 2) {
		out += string(rune(*(*uint16)(p)))
	}
	return out, nil
}

// currentUserSID returns the SID of the process token's user.
func currentUserSID() (string, error) {
	var tok syscall.Token
	if err := syscall.OpenProcessToken(syscall.Handle(currentProcess()), syscall.TOKEN_QUERY, &tok); err != nil {
		return "", err
	}
	defer tok.Close()
	var size uint32
	_, _, _ = procGetTokenInformation.Call(uintptr(tok), tokenUser, 0, 0, uintptr(unsafe.Pointer(&size)))
	if size == 0 || size > 4096 {
		return "", errors.New("config: cannot size token user")
	}
	buf := make([]byte, size)
	if r, _, err := procGetTokenInformation.Call(uintptr(tok), tokenUser,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(size), uintptr(unsafe.Pointer(&size))); r == 0 {
		return "", err
	}
	// TOKEN_USER: SID_AND_ATTRIBUTES{SID*, Attributes} then the SID bytes.
	return sidString(*(*unsafe.Pointer)(unsafe.Pointer(&buf[0])))
}

// currentProcess is the pseudo-handle for this process (GetCurrentProcess).
func currentProcess() uintptr {
	r, _, _ := kernel32CurrentProcess.Call()
	return r
}

var kernel32CurrentProcess = syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentProcess")

var (
	procConvertStringSecurityDescriptor = advapi32.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procSetNamedSecurityInfoW           = advapi32.NewProc("SetNamedSecurityInfoW")
)

const (
	sddlRevision1        = 1
	protectedDACLInfo    = 0x80000000 // PROTECTED_DACL_SECURITY_INFORMATION
	daclOnlySecurityInfo = 0x00000004
)

// secureDir replaces the directory's inherited DACL with an owner-only one. It
// is what makes the credential root actually private instead of merely failing
// a check: Windows inherits read access from the profile or temp parent that
// created it.
func secureDir(dir string) error {
	me, err := currentUserSID()
	if err != nil {
		return fmt.Errorf("config: identify current user: %w", err)
	}
	// D:P sets the DACL as protected (no inheritance); only the owner, SYSTEM
	// and Administrators keep full control.
	sddl := "D:P(A;OICI;FA;;;" + me + ")(A;OICI;FA;;;SY)(A;OICI;FA;;;BA)"
	sdText, err := syscall.UTF16PtrFromString(sddl)
	if err != nil {
		return err
	}
	var sd uintptr
	if r, _, callErr := procConvertStringSecurityDescriptor.Call(uintptr(unsafe.Pointer(sdText)),
		sddlRevision1, uintptr(unsafe.Pointer(&sd)), 0); r == 0 {
		return fmt.Errorf("config: build DACL: %w", callErr)
	}
	defer syscall.LocalFree(syscall.Handle(sd))
	var present, defaulted int32
	var dacl unsafe.Pointer
	if r, _, _ := procGetSecurityDescriptorDacl.Call(sd, uintptr(unsafe.Pointer(&present)),
		uintptr(unsafe.Pointer(&dacl)), uintptr(unsafe.Pointer(&defaulted))); r == 0 || present == 0 {
		return errors.New("config: built DACL is absent")
	}
	p, err := syscall.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	if r, _, callErr := procSetNamedSecurityInfoW.Call(uintptr(unsafe.Pointer(p)), seFileObject,
		uintptr(daclOnlySecurityInfo|protectedDACLInfo), 0, 0, uintptr(dacl), 0); r != 0 {
		return fmt.Errorf("config: restrict %s: %w", dir, callErr)
	}
	return nil
}
