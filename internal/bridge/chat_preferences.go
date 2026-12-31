package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"orcabox/internal/localfs"
)

const maxChatSettings = 4 << 20

// A full catalog may repeat a model ID as a key, a label and an allowlist
// entry. Keep the desktop limit independent from these larger agent files.
const maxNativeSettings = 8 << 20

var (
	errChatPath    = errors.New("Orca 设置路径、链接或权限不安全，未修改聊天偏好")
	errChatJSON    = errors.New("Orca 设置格式或活动配置记录无效，未修改聊天偏好")
	errChatChanged = errors.New("Orca 设置在保存期间发生变化，请稍后重试")
)

// ConfigureChatDefault changes only the portable launch default. Individual
// agent overrides and existing conversations belong to Orca.
func ConfigureChatDefault() error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	if runtime.GOOS == "linux" {
		if first := filepath.Join(home, ".config"); first != config {
			return configureChatDefaultAt(home, first, config)
		}
	}
	return configureChatDefaultAt(home, config)
}

// Walk components from the volume root. Never follow an existing symlink,
// Windows junction or other special file, including in the profile index path.
func chatFolder(dir string, create bool) error {
	vol := filepath.VolumeName(dir)
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || filepath.Dir(dir) == dir || len(vol) > 2 {
		return errChatPath
	}
	cursor := vol + string(filepath.Separator)
	rel := filepath.ToSlash(dir[len(cursor):])
	if !localfs.SafePath(rel) {
		return errChatPath
	}
	for _, part := range strings.Split(rel, "/") {
		cursor = filepath.Join(cursor, part)
		fi, err := os.Lstat(cursor)
		if errors.Is(err, fs.ErrNotExist) && create {
			if err := os.Mkdir(cursor, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
			fi, err = os.Lstat(cursor)
		}
		if err != nil {
			return err
		}
		if !fi.IsDir() || fi.Mode().Type() != os.ModeDir {
			return errChatPath
		}
	}
	return nil
}

type chatFile struct {
	info os.FileInfo
	data []byte
}

func readChatFile(name string) (chatFile, error) {
	f, err := readSettingsFile(name, 1, maxChatSettings)
	if err == nil && !utf8.Valid(f.data) {
		return chatFile{}, errChatJSON
	}
	return f, err
}

// A damaged, non-UTF-8 or zero-length file is still a valid original
// for a byte-exact backup. Validate encoding only when rendering it.
func readNativeFile(name string) (chatFile, error) {
	return readSettingsFile(name, 0, maxNativeSettings)
}

func readSettingsFile(name string, minSize, maxSize int64) (chatFile, error) {
	check := func() (os.FileInfo, error) {
		if err := chatFolder(filepath.Dir(name), false); err != nil {
			return nil, err
		}
		return os.Lstat(name)
	}
	info, err := check()
	if errors.Is(err, fs.ErrNotExist) {
		return chatFile{}, nil
	}
	if err != nil {
		return chatFile{}, err
	}
	if !info.Mode().IsRegular() || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return chatFile{}, errChatPath
	}
	if info.Size() < minSize || info.Size() > maxSize {
		return chatFile{}, errChatJSON
	}
	f, err := os.Open(name)
	if err != nil {
		return chatFile{}, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !localfs.SingleLink(f) {
		return chatFile{}, errChatPath
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil {
		return chatFile{}, err
	}
	after, err := check()
	if err != nil || !os.SameFile(actual, after) || int64(len(data)) != info.Size() ||
		!info.ModTime().Equal(after.ModTime()) {
		return chatFile{}, errChatChanged
	}
	return chatFile{actual, data}, nil
}

func chatSettingsPath(home string, configDirs []string) (string, error) {
	if err := chatFolder(home, false); err != nil {
		return "", err
	}
	fallback := filepath.Join(home, ".orca", "settings.json")
	for _, dir := range configDirs {
		if err := chatFolder(dir, false); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		for _, app := range []string{"Orca", "orca"} {
			root := filepath.Join(dir, app)
			index, err := readChatFile(filepath.Join(root, "orca-profile-index.json"))
			if err != nil {
				return "", err
			}
			if index.info == nil {
				continue
			}
			field, err := chatProperty(index.data, "activeProfileId")
			if err != nil {
				return "", err
			}
			if field.start == 0 || field.value == "local-default" {
				return fallback, nil
			}
			id := field.value
			if len(id) > 128 || !localfs.SafePath(id) || strings.HasPrefix(id, ".") ||
				strings.Trim(id, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-") != "" {
				return "", errChatPath
			}
			return filepath.Join(root, "profiles", id, "settings.json"), nil
		}
	}
	return fallback, nil
}

// Mask JSONC comments and trailing commas with spaces. Preserving byte
// offsets lets us edit just the selected token in the original document.
func maskChatComments(raw []byte) ([]byte, error) {
	return maskJSONC(raw, true)
}

func maskJSONC(raw []byte, maskTrailing bool) ([]byte, error) {
	b := bytes.Clone(raw)
	if bytes.HasPrefix(b, []byte("\xef\xbb\xbf")) {
		copy(b, "   ")
	}
	var last byte
	comma := -1
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case ' ', '\r', '\n', '\t':
			continue
		case '/':
			start := i
			switch {
			case i+1 < len(b) && b[i+1] == '/':
				for i < len(b) && b[i] != '\n' && b[i] != '\r' {
					i++
				}
			case i+1 < len(b) && b[i+1] == '*':
				end := bytes.Index(b[i+2:], []byte("*/"))
				if end < 0 {
					return nil, errChatJSON
				}
				i += end + 4
			default:
				return nil, errChatJSON
			}
			for j := start; j < i; j++ {
				b[j] = ' '
			}
			i--
			continue
		case '"':
			i++
			for i < len(b) && b[i] != '"' {
				if b[i] == '\\' {
					i++
				}
				i++
			}
			if i >= len(b) {
				return nil, errChatJSON
			}
		case ',':
			if last == '{' || last == '[' || last == ',' {
				return nil, errChatJSON
			}
			comma = i
		case '}', ']':
			if maskTrailing && last == ',' {
				b[comma] = ' '
			}
		}
		last = b[i]
	}
	return b, nil
}

type chatField struct {
	open, first, start, end int
	value                   string
}

// Validate the entire top-level object, including escaped or duplicate keys.
// Decode unrelated values as raw JSON to avoid rounding numbers or rewriting
// nested settings that happen to use a key with the same spelling.
func chatProperty(data []byte, key string) (chatField, error) {
	var result chatField
	if !json.Valid(data) {
		return result, errChatJSON
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if first, err := dec.Token(); err != nil || first != json.Delim('{') {
		return result, errChatJSON
	}
	result.open = int(dec.InputOffset())
	seen := make(map[string]bool)
	for dec.More() {
		if result.first == 0 {
			result.first = int(dec.InputOffset())
		}
		token, err := dec.Token()
		name, ok := token.(string)
		if err != nil || !ok || seen[name] {
			return result, errChatJSON
		}
		seen[name] = true
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return result, errChatJSON
		}
		if name == key {
			if raw[0] != '"' || json.Unmarshal(raw, &result.value) != nil {
				return result, errChatJSON
			}
			result.end = int(dec.InputOffset())
			result.start = result.end - len(raw)
		}
	}
	return result, nil
}

func chatPreference(raw []byte) ([]byte, error) {
	clean, err := maskChatComments(raw)
	if err != nil {
		return nil, err
	}
	field, err := chatProperty(clean, "agents.openAs")
	if err != nil {
		return nil, err
	}
	var add string
	start, end := field.start, field.end
	if start != 0 {
		switch field.value {
		case "chat":
			return raw, nil
		case "terminal":
			add = `"chat"`
		default:
			return nil, errChatJSON
		}
	} else {
		start, end = field.open, field.open
		add = `"agents.openAs": "chat"`
		if field.first != 0 {
			add += ","
		}
		if bytes.Contains(raw[start:bytes.LastIndexByte(clean, '}')], []byte("\n")) {
			eol, indent := "\n", "  "
			if bytes.Contains(raw, []byte("\r\n")) {
				eol = "\r\n"
			}
			if n := bytes.LastIndexByte(raw[:field.first], '\n'); n >= 0 {
				if spaces := raw[n+1 : field.first]; len(bytes.TrimSpace(spaces)) == 0 {
					indent = string(spaces)
				}
			}
			add = eol + indent + add
		} else if field.first != 0 && raw[start] == '"' {
			add += " "
		}
	}
	out := make([]byte, 0, len(raw)+len(add))
	out = append(out, raw[:start]...)
	out = append(out, add...)
	out = append(out, raw[end:]...)
	return out, nil
}

func configureChatDefaultAt(home string, configDirs ...string) error {
	name, err := chatSettingsPath(home, configDirs)
	if err != nil {
		return err
	}
	original, err := readChatFile(name)
	if err != nil {
		return err
	}
	data := []byte("{\n  \"agents.openAs\": \"chat\"\n}\n")
	if original.info != nil {
		data, err = chatPreference(original.data)
		if err != nil || bytes.Equal(original.data, data) {
			return err
		}
		if original.info.Mode().Perm()&0200 == 0 || len(data) > maxChatSettings {
			return errChatPath
		}
	}
	return saveChatPreference(home, configDirs, name, original, data)
}

func saveChatPreference(home string, configDirs []string, name string, original chatFile, data []byte) error {
	dir := filepath.Dir(name)
	if err := chatFolder(dir, true); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".orca-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := prepareChatTemp(name, tmp.Name(), original.info != nil); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Re-resolve the profile and compare the prior file immediately before
	// publication. A concurrent settings edit must not be silently lost.
	now, err := chatSettingsPath(home, configDirs)
	if err != nil || now != name {
		return errChatChanged
	}
	current, err := readChatFile(name)
	if err != nil {
		return err
	}
	if original.info == nil {
		// Publish only if no other process created preferences in the meantime.
		if current.info != nil {
			return errChatChanged
		}
		return os.Link(tmp.Name(), name)
	}
	if current.info == nil || !os.SameFile(current.info, original.info) || !bytes.Equal(original.data, current.data) ||
		current.info.Mode() != original.info.Mode() || !current.info.ModTime().Equal(original.info.ModTime()) {
		return errChatChanged
	}
	// A writable directory alone is not permission to replace a read-only
	// document. Check the file's ACL without truncating or modifying it.
	f, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	fi, err := f.Stat()
	ok := err == nil && os.SameFile(current.info, fi) && localfs.SingleLink(f)
	if err := f.Close(); err != nil || !ok {
		return errChatChanged
	}
	if err := preserveChatPermissions(name, tmp.Name(), original.info.Mode()); err != nil {
		return err
	}
	return localfs.ReplaceFile(tmp.Name(), name)
}
