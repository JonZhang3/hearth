package runtime

import (
	"cmp"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	c "github.com/JonZhang3/hearth/internal/contracts"
	"github.com/google/uuid"
)

// sharedLoginFile holds an account's saved sign-in in its account directory.
const sharedLoginFile = "login.json"

// sharedLoginRest is how long a look at the CLI's sign-in holds for the launches
// that follow it.
const sharedLoginRest = 5 * time.Second

// savedLogin is an account's copy of a sign-in. Only the vault opens Sealed; the
// rest tells whose sign-in the CLI has without opening it.
type savedLogin struct {
	Subject string `json:"subject,omitempty"`
	Email   string `json:"email,omitempty"`
	Grant   string `json:"grant"`
	Sealed  string `json:"sealed"`
}

// holds reports a saved copy of the account login belongs to.
func (saved savedLogin) holds(login *antigravityLogin) bool {
	if saved.Subject != "" && login.subject != "" {
		return saved.Subject == login.subject
	}
	// The CLI drops who a sign-in belongs to when it renews it.
	return saved.Grant == login.grant || saved.Email != "" && login.email != "" && strings.EqualFold(saved.Email, login.email)
}

// sharedLogins runs the accounts of a Provider whose CLI has one sign-in for the
// whole computer. An account is a copy of a sign-in: choosing it puts the copy in
// the CLI's own store, for every Chat, Terminal and other program there. The
// instance's selected account is the one whose sign-in the CLI has, nil when that
// one is not saved.
type sharedLogins struct {
	mu         sync.Mutex
	executions *ProviderAccountExecutions
	storage    sharedLoginStorage
	// store is where the CLI of an instance keeps its sign-in.
	store func(c.ProviderInstanceConfig) (*antigravityLoginStore, error)
	// changed tells that an instance's selected account changed by itself.
	changed func(instance string)
	seen    map[string]sharedLoginSight // The last look at each instance's sign-in.
	// refused is set once a look failed. The system may have asked the person, so
	// only what they do themselves looks again.
	refused bool
}

type sharedLoginSight struct {
	at    time.Time
	email string
	found bool
}

type sharedLoginStorage interface {
	ListProviders() ([]c.ProviderInstanceConfig, error)
	ListProviderAccounts(string) ([]StoredProviderAccount, error)
	SaveProviderAccount(StoredProviderAccount) (*StoredProviderAccount, error)
	GetProviderAccountSelection(string) (*string, error)
	SaveProviderAccountSelection(string, *string) error
}

func newSharedLogins(executions *ProviderAccountExecutions, storage sharedLoginStorage) *sharedLogins {
	return &sharedLogins{executions: executions, storage: storage, seen: map[string]sharedLoginSight{}, store: func(config c.ProviderInstanceConfig) (*antigravityLoginStore, error) {
		env, err := BuildProviderEnvironment(config, executions.environment(), nil, executions.home, executions.cwd)
		if err != nil {
			return nil, err
		}
		return newAntigravityLoginStore(config, env, executions.home)
	}}
}

func readSavedLogin(account StoredProviderAccount) (saved savedLogin, ok bool) {
	raw, err := os.ReadFile(filepath.Join(account.AuthPath, sharedLoginFile))
	return saved, err == nil && json.Unmarshal(raw, &saved) == nil && saved.Sealed != ""
}

// match finds the account login belongs to, nil if none is saved.
func (l *sharedLogins) match(accounts []StoredProviderAccount, login *antigravityLogin) (*StoredProviderAccount, savedLogin) {
	for i := range accounts {
		if saved, ok := readSavedLogin(accounts[i]); ok && saved.holds(login) {
			return &accounts[i], saved
		}
	}
	return nil, savedLogin{}
}

// save makes login the copy of its account, a new one if it has none, and returns
// the account's ID.
func (l *sharedLogins) save(config c.ProviderInstanceConfig, login *antigravityLogin) (string, error) {
	accounts, err := l.storage.ListProviderAccounts(config.InstanceID)
	if err != nil {
		return "", err
	}
	account, saved := l.match(accounts, login)
	added := account == nil
	now := time.Now().UTC().Format("2006-01-02T15:04:05.000Z")
	if added {
		id := uuid.NewString()
		path := filepath.Join(l.executions.root, config.Kind, config.InstanceID, id, "auth")
		if err := createManagedAccountDirectory(path, config.InstanceID, id); err != nil {
			return "", err
		}
		account = &StoredProviderAccount{AuthPath: path, Summary: c.ProviderManagedAccountSummary{
			AccountID: id, ProviderInstanceID: config.InstanceID, Provider: config.Kind, AuthStatus: "authenticated", CreatedAt: now,
		}}
	}
	err = func() error {
		if _, err := AssertOwnedProviderAccountPath(l.executions.root, config, account.Summary.AccountID, account.AuthPath); err != nil {
			return err
		}
		renewed := saved.Grant == login.grant
		saved.Subject, saved.Email, saved.Grant = cmp.Or(login.subject, saved.Subject), cmp.Or(login.email, saved.Email), login.grant
		if saved.Sealed, err = providerVault("encrypt", login.text); err != nil {
			return sshPromptError("PROVIDER_LOGIN_STORAGE_UNAVAILABLE", "System secure storage is unavailable for Provider sign-ins.")
		}
		raw, err := json.Marshal(saved)
		if err != nil {
			return err
		}
		if err := writeFileAtomically(filepath.Join(account.AuthPath, sharedLoginFile), raw); err != nil {
			return err
		}
		if renewed {
			return nil
		}
		account.Summary.Email, account.Summary.UpdatedAt, account.Summary.LastAuthenticatedAt = saved.Email, now, now
		_, err = l.storage.SaveProviderAccount(*account)
		return err
	}()
	if err != nil && added {
		_ = os.RemoveAll(filepath.Dir(account.AuthPath))
	}
	return account.Summary.AccountID, err
}

// look reads the sign-in the CLI of an instance has.
func (l *sharedLogins) look(config c.ProviderInstanceConfig) (*antigravityLogin, *antigravityLoginStore, error) {
	store, err := l.store(config)
	if err != nil {
		return nil, nil, err
	}
	login, _, err := store.read()
	l.refused = err != nil
	if err != nil {
		log.Printf("Antigravity's sign-in was not read: %v", err)
		return nil, nil, sshPromptError("PROVIDER_LOGIN_UNREADABLE", "The system did not let Hearth read Antigravity's sign-in.")
	}
	l.see(config, login)
	return login, store, nil
}

func (l *sharedLogins) see(config c.ProviderInstanceConfig, login *antigravityLogin) {
	sight := sharedLoginSight{at: time.Now(), found: login != nil}
	if login != nil {
		sight.email = login.email
	}
	l.seen[config.InstanceID] = sight
}

// selectAccount records the account whose sign-in the CLI has.
func (l *sharedLogins) selectAccount(instance string, account *string) error {
	previous, err := l.storage.GetProviderAccountSelection(instance)
	if err != nil || rotationKey(previous) == rotationKey(account) {
		return err
	}
	if err := l.storage.SaveProviderAccountSelection(instance, account); err != nil {
		return err
	}
	if l.changed != nil {
		l.changed(instance)
	}
	return nil
}

// Follow brings an instance's selected account in line with the sign-in its CLI
// has. rest accepts a recent look instead of another one.
//
// A CLI that was running during a switch can write its own sign-in back when it
// renews it. That one is the copy Hearth has, so the selected account's returns to
// its place. A sign-in Hearth has no copy of is the person's, made elsewhere: the
// selection goes along.
func (l *sharedLogins) Follow(config c.ProviderInstanceConfig, rest bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.follow(config, rest, true)
}

func (l *sharedLogins) follow(config c.ProviderInstanceConfig, rest, restore bool) error {
	if l.refused || rest && time.Since(l.seen[config.InstanceID].at) < sharedLoginRest {
		return nil
	}
	accounts, err := l.storage.ListProviderAccounts(config.InstanceID)
	if err != nil || len(accounts) == 0 {
		// Someone with a single account keeps the CLI's sign-in to themselves.
		return err
	}
	login, store, err := l.look(config)
	if err != nil {
		return err
	}
	if login == nil {
		return l.selectAccount(config.InstanceID, nil)
	}
	account, saved := l.match(accounts, login)
	if account == nil {
		return l.selectAccount(config.InstanceID, nil)
	}
	selected, err := l.storage.GetProviderAccountSelection(config.InstanceID)
	if err != nil {
		return err
	}
	if saved.Grant != login.grant {
		if _, err := l.save(config, login); err != nil {
			return err
		}
	} else if restore && selected != nil && *selected != account.Summary.AccountID {
		return l.put(config, store, accounts, *selected, login)
	}
	return l.selectAccount(config.InstanceID, &account.Summary.AccountID)
}

// put gives the CLI the sign-in of an account in place of current.
func (l *sharedLogins) put(config c.ProviderInstanceConfig, store *antigravityLoginStore, accounts []StoredProviderAccount, id string, current *antigravityLogin) error {
	for _, account := range accounts {
		if account.Summary.AccountID != id {
			continue
		}
		if _, err := AssertOwnedProviderAccountPath(l.executions.root, config, id, account.AuthPath); err != nil {
			return err
		}
		saved, ok := readSavedLogin(account)
		if !ok {
			return errors.New("Provider account does not exist.")
		}
		text, err := providerVault("decrypt", saved.Sealed)
		if err != nil {
			return sshPromptError("PROVIDER_LOGIN_STORAGE_UNAVAILABLE", "System secure storage is unavailable for Provider sign-ins.")
		}
		login := parseAntigravityLogin(text)
		if err := store.write(login, current); err != nil {
			log.Printf("Antigravity's sign-in was not replaced: %v", err)
			return sshPromptError("PROVIDER_LOGIN_NOT_REPLACED", "Antigravity's sign-in could not be replaced.")
		}
		l.see(config, login)
		return l.selectAccount(config.InstanceID, &id)
	}
	return errors.New("Provider account does not exist.")
}

// Save adds the account the CLI is signed in to, or renews the copy of it.
func (l *sharedLogins) Save(config c.ProviderInstanceConfig) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	login, _, err := l.look(config)
	if err != nil {
		return err
	}
	if login == nil {
		return sshPromptError("PROVIDER_LOGIN_MISSING", "Antigravity is not signed in.")
	}
	id, err := l.save(config, login)
	if err != nil {
		return err
	}
	return l.selectAccount(config.InstanceID, &id)
}

// Select signs the CLI in to an account. The sign-in it replaces is saved first,
// also one that was no account yet: the CLI has the only copy of it.
func (l *sharedLogins) Select(config c.ProviderInstanceConfig, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	login, store, err := l.look(config)
	if err != nil {
		return err
	}
	if login != nil {
		current, err := l.save(config, login)
		if err != nil {
			return err
		}
		if current == id {
			return l.selectAccount(config.InstanceID, &id)
		}
	}
	accounts, err := l.storage.ListProviderAccounts(config.InstanceID)
	if err != nil {
		return err
	}
	if err := l.put(config, store, accounts, id, login); err != nil {
		return err
	}
	// The other instances of the Provider use the same sign-in.
	configs, err := l.storage.ListProviders()
	if err != nil {
		return err
	}
	for _, other := range configs {
		if other.Kind == config.Kind && other.InstanceID != config.InstanceID {
			if err := l.follow(other, false, false); err != nil {
				log.Printf("Provider account of %s was not updated: %v", other.InstanceID, err)
			}
		}
	}
	return nil
}

// System describes the sign-in the CLI of an instance had at the last look.
func (l *sharedLogins) System(instance string) c.ProviderSystemAccountSummary {
	l.mu.Lock()
	defer l.mu.Unlock()
	summary := c.ProviderSystemAccountSummary{AuthStatus: "unknown"}
	if sight := l.seen[instance]; sight.found {
		summary.AuthStatus = "authenticated"
		if sight.email != "" {
			summary.Email = &sight.email
		}
	}
	return summary
}
