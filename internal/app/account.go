// SPDX-License-Identifier: AGPL-3.0-only

package app

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	koloid "github.com/ciranda-dev/kolo-id"
	"github.com/ciranda-dev/myna/internal/photo"
	"github.com/ciranda-dev/myna/internal/secret"
	"github.com/wailsapp/wails/v3/pkg/application"
)

const wordsService = "dev.ciranda.myna.words"

var (
	errCancelled  = secret.ErrCancelled
	errBadWords   = errors.New("myna: check the words and try again")
	errNotShowing = errors.New("myna: show the words first")
)

const (
	WordsUnsaved = "unsaved"
	WordsShown   = "shown"
	WordsChecked = "checked"
	// WordsElsewhere is a linked device: the words stay on the device the account was made on.
	WordsElsewhere = "elsewhere"
)

var errWordsElsewhere = codeErr("words_elsewhere", "your 24 words are on the device where you made your account. Open Myna there to see them")

// Identity is the person on this computer. Name and Photo are shared with the person's other devices through
// the store; the rest stays on this device in account.json.
type Identity struct {
	Name        string    `json:"name,omitempty"`
	Person      string    `json:"person"`
	Device      string    `json:"device"`
	Words       string    `json:"words"`
	RemindAt    time.Time `json:"remindAt"`
	Laters      int       `json:"laters"`
	NoReminders bool      `json:"noReminders"`
	// LockCard says the card that offers to lock Myna was answered on this device: it shows once.
	LockCard bool   `json:"lockCard"`
	Photo    string `json:"photo,omitempty"`
	TourDone bool   `json:"tourDone"`
}

type profile struct {
	Name  string `json:"name"`
	Photo string `json:"photo"`
}

type AccountService struct {
	dir   string
	store *Store
	// devices runs the sync of the account; nil keeps the records in files.
	devices *DeviceService
	// lock is asked before the words show; nil is no lock.
	lock    *PrivacyService
	mu      sync.Mutex
	showing bool
	// passUntil is when a PIN typed for the words stops opening them (OpenWords).
	passUntil time.Time
}

func (s *AccountService) Current() (*Identity, error) {
	a, err := readAccount(s.dir)
	if err != nil || a == nil {
		return nil, err
	}
	var p profile
	if ok, err := s.store.Get("profile", &p); err != nil {
		return nil, err
	} else if ok {
		a.Name, a.Photo = p.Name, p.Photo
	}
	return a, nil
}

func (s *AccountService) AsksSystem() bool { return runtime.GOOS == "darwin" }

func (s *AccountService) Create(name string) (*Identity, error) {
	phrase, err := koloid.GeneratePhrase()
	if err != nil {
		return nil, err
	}
	defer phrase.Clear()
	return s.create(name, phrase, Identity{Words: WordsUnsaved, RemindAt: time.Now()}, false)
}

// Restore signs this computer in with the words. They were typed, so they are known to be saved.
func (s *AccountService) Restore(name, words string) (*Identity, error) {
	phrase, err := koloid.ParsePhrase(words)
	if err != nil {
		return nil, errBadWords
	}
	defer phrase.Clear()
	return s.create(name, phrase, Identity{Words: WordsChecked, NoReminders: true}, true)
}

// RestoreFromFile reads the words from a file the person picks, so they never pass through the window.
func (s *AccountService) RestoreFromFile(name string) (*Identity, error) {
	path, err := application.Get().Dialog.OpenFile().
		SetTitle("Open your saved words").
		AddFilter("Text", "*.txt").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return nil, errCancelled
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4096))
	if err != nil {
		return nil, err
	}
	return s.Restore(name, string(b))
}

// create makes this device an approver of the person. With sync on, a new account founds the replicated state and
// a restored one waits for another device of the person to let it in; its profile comes from there.
func (s *AccountService) create(name string, phrase *koloid.Phrase, a Identity, restore bool) (*Identity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 40 {
		return nil, errors.New("myna: a name has 1 to 40 characters")
	}
	if cur, err := s.Current(); err != nil {
		return nil, err
	} else if cur != nil {
		return nil, errors.New("myna: this computer already has an account")
	}

	person, err := phrase.Person()
	if err != nil {
		return nil, err
	}
	defer person.Clear()
	device, err := koloid.Generate()
	if err != nil {
		return nil, err
	}
	offer, err := person.OfferDeviceCert(device.PublicKey(), &koloid.IssueOptions{Serial: 1, Approver: true})
	if err != nil {
		return nil, err
	}
	cert, err := device.AcceptDeviceCert(offer, person.PublicKey())
	if err != nil {
		return nil, err
	}

	a.Name = name
	a.Person = hex.EncodeToString(person.PublicKey())
	a.Device = deviceLabel(device.PublicKey())

	// account.json is written last: until it exists the folder holds no account and a new try starts over
	if err := clearDevice(s.dir); err != nil {
		return nil, err
	}
	fail := func(err error) (*Identity, error) {
		if s.devices != nil {
			s.devices.close()
		}
		clearDevice(s.dir)
		deleteSecret(wordsService, a.Person)
		return nil, plainErr(err)
	}
	if err := device.SaveNew(filepath.Join(s.dir, "device.key")); err != nil {
		return fail(err)
	}
	if err := koloid.SaveCert(filepath.Join(s.dir, "device.cert"), cert); err != nil {
		return fail(err)
	}
	if err := secret.Save(wordsService, a.Person, strings.Join(phrase.Words(), " ")); err != nil {
		return fail(err)
	}
	if s.devices != nil {
		if err := s.devices.found(device, cert, person, restore); err != nil {
			return fail(err)
		}
	}
	if !restore || s.devices == nil {
		if err := s.store.Put("profile", profile{Name: a.Name, Photo: a.Photo}); err != nil {
			return fail(err)
		}
	}
	if err := s.store.Put("version", storeVersion); err != nil {
		return fail(err)
	}
	if err := writeAccount(s.dir, &a); err != nil {
		return fail(err)
	}
	return &a, nil
}

// clearDevice removes what an account creation or a link that did not finish left in the data folder.
func clearDevice(dir string) error {
	if err := secureData(dir); err != nil {
		return err
	}
	for _, name := range []string{"device.key", "device.cert", "sync"} {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return nil
}

// ShowWords asks Touch ID where this computer has it, else the PIN when a lock is set (pin), and keeps the window
// out of screenshots and recordings until HideWords. With neither, the window's hold to reveal is the only ask.
func (s *AccountService) ShowWords(pin string) ([]string, error) {
	a, err := s.account()
	if err != nil {
		return nil, err
	}
	if a.Words == WordsElsewhere {
		return nil, errWordsElsewhere
	}
	s.mu.Lock()
	passed := pin == "" && time.Now().Before(s.passUntil)
	s.passUntil = time.Time{}
	s.mu.Unlock()
	switch {
	case passed:
	case s.lock == nil:
		err = wordsTouchID(false)
	default:
		err = s.lock.proveForWords(pin)
	}
	if err == nil && s.lock != nil && s.lock.Locked() {
		err = errLocked
	}
	if err != nil {
		return nil, err
	}
	words, err := loadSecret(wordsService, a.Person)
	if err != nil {
		return nil, err
	}
	protectWindow(true)
	s.mu.Lock()
	s.showing = true
	s.mu.Unlock()
	if a.Words == WordsUnsaved {
		a.Words = WordsShown
		if err := s.save(a); err != nil {
			return nil, err
		}
	}
	return strings.Fields(words), nil
}

// OpenWords checks the PIN before the hold to reveal, as Capy does: the next ShowWords within a minute asks nothing
// more, and nothing shows or counts as shown until then.
func (s *AccountService) OpenWords(pin string) error {
	if s.lock == nil || s.lock.State().Mode == LockOff {
		return errors.New("myna: no lock is set")
	}
	if pin == "" {
		return errPINNeeded
	}
	if err := s.lock.proveForWords(pin); err != nil {
		return err
	}
	s.mu.Lock()
	s.passUntil = time.Now().Add(time.Minute)
	s.mu.Unlock()
	return nil
}

func (s *AccountService) HideWords() {
	s.mu.Lock()
	s.showing = false
	s.mu.Unlock()
	protectWindow(false)
}

// CopyWords puts the words on the clipboard marked as a password, and clears them after a minute if they are
// still there.
func (s *AccountService) CopyWords() error {
	words, err := s.shownWords()
	if err != nil {
		return err
	}
	secret.Copy(words)
	return nil
}

func (s *AccountService) SaveWordsToFile() (bool, error) {
	words, err := s.shownWords()
	if err != nil {
		return false, err
	}
	path, err := application.Get().Dialog.SaveFile().
		SetFilename("myna-recovery-words.txt").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return false, nil
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return false, err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return false, err
	}
	if _, err := f.WriteString(words + "\n"); err != nil {
		f.Close()
		return false, err
	}
	return true, f.Close()
}

// CheckWords takes three positions (1 to 24) and the words typed for them.
func (s *AccountService) CheckWords(answers map[int]string) (bool, error) {
	a, err := s.account()
	if err != nil {
		return false, err
	}
	if a.Words == WordsElsewhere {
		return false, errWordsElsewhere
	}
	words, err := loadSecret(wordsService, a.Person)
	if err != nil {
		return false, err
	}
	list := strings.Fields(words)
	if len(answers) != 3 {
		return false, errors.New("myna: check three words")
	}
	for pos, typed := range answers {
		if pos < 1 || pos > len(list) || strings.ToLower(strings.TrimSpace(typed)) != list[pos-1] {
			return false, nil
		}
	}
	a.Words = WordsChecked
	return true, s.save(a)
}

func (s *AccountService) RemindLater() (*Identity, error) {
	a, err := s.account()
	if err != nil {
		return nil, err
	}
	a.Laters++
	wait := 30 * 24 * time.Hour
	if a.Laters == 1 {
		wait = 7 * 24 * time.Hour
	}
	a.RemindAt = time.Now().Add(wait)
	return a, s.save(a)
}

func (s *AccountService) StopReminders() (*Identity, error) {
	a, err := s.account()
	if err != nil {
		return nil, err
	}
	a.NoReminders = true
	return a, s.save(a)
}

// SkipLockCard puts away the card that offers to lock Myna. It does not come back; Privacy and security keeps the lock.
func (s *AccountService) SkipLockCard() (*Identity, error) {
	a, err := s.account()
	if err != nil {
		return nil, err
	}
	if a.LockCard {
		return a, nil
	}
	a.LockCard = true
	return a, writeAccount(s.dir, a)
}

// LogOut makes this computer forget the account. The same words bring it back. With sync on, the keys and logins
// stay with the person's other devices: only this device's copy and its keychain items go.
func (s *AccountService) LogOut() error {
	a, err := s.account()
	if err != nil {
		return err
	}
	if s.lock != nil && s.lock.Locked() {
		return errLocked
	}
	s.HideWords()
	if s.devices != nil && s.devices.forget() {
		s.store.use(nil)
	} else {
		forgetPlatforms(s.store, a.Person)
	}
	if err := deleteSecret(wordsService, a.Person); err != nil {
		return err
	}
	if err := newLockFile(s.dir, a).forget(); err != nil {
		return err
	}
	return removeData(s.dir)
}

// secureData makes the data folder private, as kolo-id demands of the folder of a key: 0700 for the folder, 0600 for
// the device key and certificate. Only a plain folder or file is changed, never what a link points to.
func secureData(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return plainErr(err)
	}
	for path, mode := range map[string]fs.FileMode{dir: 0o700, filepath.Join(dir, "device.key"): 0o600, filepath.Join(dir, "device.cert"): 0o600} {
		fi, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) || err == nil && (fi.Mode()&fs.ModeSymlink != 0 || fi.Mode().Perm() == mode) {
			continue
		}
		if err == nil {
			err = os.Chmod(path, mode)
		}
		if err != nil {
			return plainErr(err)
		}
	}
	return nil
}

var errNotPrivate = codeErr("data_not_private", "Myna's data folder can be opened by other users of this computer, so Myna does not use it. Make the folder private to you and open Myna again")

// plainErr turns what the system or kolo-id says about the data folder into a sentence for the window.
func plainErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, koloid.ErrInsecureKeyFile):
		return errNotPrivate
	case errors.Is(err, fs.ErrPermission):
		return codeErr("data_not_writable", "Myna cannot write to its data folder. Check that it belongs to you and open Myna again")
	}
	return err
}

// removeData empties the data folder but keeps the owner lock and the local channel of the running app.
func removeData(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		switch e.Name() {
		case "owner.lock", "ipc.json", "myna.sock":
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}

func (s *AccountService) FinishTour() (*Identity, error) {
	a, err := s.account()
	if err != nil {
		return nil, err
	}
	a.TourDone = true
	return a, s.save(a)
}

func (s *AccountService) SetName(name string) (*Identity, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 40 {
		return nil, errors.New("myna: a name has 1 to 40 characters")
	}
	a, err := s.account()
	if err != nil {
		return nil, err
	}
	a.Name = name
	return a, s.save(a)
}

func (s *AccountService) ChangePhoto() (*Identity, error) {
	path, err := application.Get().Dialog.OpenFile().
		SetTitle("Choose a photo").
		AddFilter("Images", "*.png;*.jpg;*.jpeg;*.webp").
		PromptForSingleSelection()
	if err != nil || path == "" {
		return nil, errCancelled
	}
	p, err := photo.FromFile(path)
	if err != nil {
		return nil, err
	}
	a, err := s.account()
	if err != nil {
		return nil, err
	}
	a.Photo = p
	return a, s.save(a)
}

func (s *AccountService) RemovePhoto() (*Identity, error) {
	a, err := s.account()
	if err != nil {
		return nil, err
	}
	a.Photo = ""
	return a, s.save(a)
}

func (s *AccountService) account() (*Identity, error) {
	a, err := s.Current()
	if err != nil {
		return nil, err
	}
	if a == nil {
		return nil, errors.New("myna: no account on this computer")
	}
	return a, nil
}

func (s *AccountService) shownWords() (string, error) {
	s.mu.Lock()
	showing := s.showing
	s.mu.Unlock()
	if !showing {
		return "", errNotShowing
	}
	a, err := s.account()
	if err != nil {
		return "", err
	}
	return loadSecret(wordsService, a.Person)
}

func protectWindow(on bool) {
	if app := application.Get(); app != nil {
		if w := app.Window.Current(); w != nil {
			w.SetContentProtection(on)
		}
	}
}

func (s *AccountService) save(a *Identity) error {
	if err := s.store.Put("profile", profile{Name: a.Name, Photo: a.Photo}); err != nil {
		return err
	}
	return writeAccount(s.dir, a)
}

// readAccount returns what belongs to this device only, with no name or photo: nil when there is no account.
func readAccount(dir string) (*Identity, error) {
	b, err := os.ReadFile(filepath.Join(dir, "account.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var a Identity
	return &a, json.Unmarshal(b, &a)
}

// writeAccount keeps what belongs to this device only.
func writeAccount(dir string, a *Identity) error {
	local := *a
	local.Name, local.Photo = "", ""
	b, err := json.MarshalIndent(local, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, "account.json"), b)
}

func deviceLabel(key []byte) string {
	kind := map[string]string{"darwin": "Mac", "windows": "Windows", "linux": "Linux"}[runtime.GOOS]
	if kind == "" {
		kind = runtime.GOOS
	}
	return kind + " · " + hex.EncodeToString(key)[:6]
}
