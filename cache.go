package cache

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/gildas/go-core"
	"github.com/gildas/go-errors"
	"github.com/google/uuid"
)

// Cache is a cache
//
// Set, SetWithExpiration, Get, and Clear are safe for concurrent use by multiple goroutines.
// Persistent caches are also safe to share between processes: files are written atomically.
//
// WithExpiration and WithEncryptionKey are meant to configure the cache before it is used,
// they must not be called concurrently with the other methods.
//
// Get returns a copy of the cached item. As the copy is shallow, the slices, maps, and pointers
// of the item are shared with the cache and must not be modified.
type Cache[T any] struct {
	Name          string
	Items         sync.Map
	Expiration    time.Duration
	persistent    bool
	folder        string
	encryptionKey []byte
}

type CacheOption int

const (
	// CacheOptionNone is the default option
	CacheOptionNone CacheOption = iota
	// CacheOptionPersistent tells the cache to persist the data
	CacheOptionPersistent
)

// record is a cache record with an optional expiration time.
type record[T any] struct {
	Item       T
	Expiration uint64
}

// New creates a new Cache
func New[T any](name string, option ...CacheOption) *Cache[T] {
	cache := &Cache[T]{Name: name}
	for _, opt := range option {
		switch opt {
		case CacheOptionPersistent:
			cache.persistent = true
			cache.folder, _ = os.UserCacheDir()
			cache.folder = filepath.Join(cache.folder, cache.Name)
		}
	}
	return cache
}

// WithExpiration sets the expiration time for the cache
func (cache *Cache[T]) WithExpiration(expiration time.Duration) *Cache[T] {
	cache.Expiration = expiration
	return cache
}

// WithEncryptionKey sets the encryption key for the cache
func (cache *Cache[T]) WithEncryptionKey(key []byte) *Cache[T] {
	cache.encryptionKey = key
	cache.persistent = true
	cache.folder, _ = os.UserCacheDir()
	cache.folder = filepath.Join(cache.folder, cache.Name)
	return cache
}

// Set sets an item in the cache
func (cache *Cache[T]) Set(item T, key ...string) (err error) {
	return cache.SetWithExpiration(item, cache.Expiration, key...)
}

// SetWithExpiration sets an item in the cache with a custom expiration
func (cache *Cache[T]) SetWithExpiration(item T, expiration time.Duration, key ...string) (err error) {
	var r record[T]

	if identifiable, ok := any(item).(core.Identifiable); ok {
		key = append(key, identifiable.GetID().String())
	}
	if identifiable, ok := any(item).(core.StringIdentifiable); ok {
		key = append(key, identifiable.GetID())
	}
	if named, ok := any(item).(core.Named); ok {
		key = append(key, named.GetName())
	}
	if len(key) == 0 {
		return errors.ArgumentMissing.With("key")
	}

	if expiration == 0 {
		r = record[T]{Item: item} // The Record does not expire
	} else {
		r = record[T]{Item: item, Expiration: uint64(time.Now().Add(expiration).UnixNano())}
	}
	for _, k := range key {
		cache.Items.Store(k, &r)
		if cache.persistent {
			var data []byte

			if data, err = json.Marshal(r); err == nil {
				if len(cache.encryptionKey) > 0 {
					if data, err = cache.encrypt(data); err != nil {
						return
					}
				}
				err = cache.writeFile(cache.filename(k), data)
			}
		}
	}
	return
}

// writeFile writes the data to the file atomically
func (cache *Cache[T]) writeFile(filename string, data []byte) (err error) {
	// The data is written to a temporary file in the cache folder, which is then renamed to the target file.
	// This way, concurrent readers (goroutines or other processes) never see a partially written file,
	// and concurrent writers cannot interleave their data.
	if err = os.MkdirAll(cache.folder, 0700); err != nil {
		return err
	}
	temp, err := os.CreateTemp(cache.folder, ".tmp-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = temp.Close()
			_ = os.Remove(temp.Name())
		}
	}()
	if err = temp.Chmod(0600); err != nil {
		return err
	}
	if _, err = temp.Write(data); err != nil {
		return err
	}
	if err = temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), filename)
}

// Get gets an item from the cache
func (cache *Cache[T]) Get(key string) (*T, error) {
	var r *record[T]

	if item, found := cache.Items.Load(key); found {
		r = item.(*record[T])
	} else if !cache.persistent {
		return nil, errors.NotFound.With("key", key)
	} else {
		data, err := os.ReadFile(cache.filename(key))
		if err != nil {
			return nil, errors.NotFound.With("key", key)
		}
		if len(cache.encryptionKey) > 0 {
			if data, err = cache.decrypt(data); err != nil {
				return nil, err
			}
		}
		var fromDisk record[T]
		if err = json.Unmarshal(data, &fromDisk); err != nil {
			return nil, errors.NotFound.With("key", key)
		}
		// If another goroutine stored a record while we were reading the disk, its record is newer than ours
		item, _ := cache.Items.LoadOrStore(key, &fromDisk)
		r = item.(*record[T])
	}

	// If the item has expired, it is removed from the cache (memory and disk) and errors.NotFound is returned.
	// We only remove the record we looked at: if another goroutine stored a new record meanwhile, it is kept.
	if r.isExpired() {
		if cache.Items.CompareAndDelete(key, r) && cache.persistent {
			_ = os.Remove(cache.filename(key))
		}
		return nil, errors.NotFound.With("key", key)
	}
	item := r.Item
	return &item, nil
}

// Delete deletes the items stored under the given keys from the cache (memory and disk)
//
// Deleting a key that is not in the cache is not an error, so Delete can be used to invalidate a key
// whether it is cached or not.
//
// An item stored under several keys (see Set) is still available under the keys that were not deleted.
func (cache *Cache[T]) Delete(keys ...string) error {
	for _, key := range keys {
		cache.Items.Delete(key)
		if cache.persistent {
			if err := os.Remove(cache.filename(key)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}

// filename gets the name of the file that persists the given key
func (cache *Cache[T]) filename(key string) string {
	return filepath.Join(cache.folder, uuid.NewSHA1(uuid.Nil, []byte(key)).String())
}

// isExpired tells if the record has expired
//
// A record with no expiration never expires.
func (r record[T]) isExpired() bool {
	return r.Expiration > 0 && uint64(time.Now().UnixNano()) > r.Expiration
}

// Clear clears the cache
func (cache *Cache[T]) Clear() error {
	cache.Items.Range(func(key, value any) bool {
		cache.Items.Delete(key)
		return true
	})
	if cache.persistent {
		return os.RemoveAll(cache.folder)
	}
	return nil
}

// encrypt encrypts data using AES
func (cache *Cache[T]) encrypt(data []byte) (encrypted []byte, err error) {
	var block cipher.Block

	if block, err = aes.NewCipher(cache.encryptionKey); err == nil {
		var gcm cipher.AEAD

		if gcm, err = cipher.NewGCM(block); err == nil {
			nonce := make([]byte, gcm.NonceSize())
			if _, err = io.ReadFull(rand.Reader, nonce); err == nil {
				return gcm.Seal(nonce, nonce, data, nil), nil
			}
		}
	}
	return nil, err
}

// decrypt decrypts data using AES
func (cache *Cache[T]) decrypt(data []byte) (decrypted []byte, err error) {
	var block cipher.Block

	if block, err = aes.NewCipher(cache.encryptionKey); err == nil {
		var gcm cipher.AEAD

		if gcm, err = cipher.NewGCM(block); err == nil {
			nonceSize := gcm.NonceSize()
			if len(data) >= nonceSize {
				nonce, ciphertext := data[:nonceSize], data[nonceSize:]
				return gcm.Open(nil, nonce, ciphertext, nil)
			}
			return nil, errors.New("ciphertext too short")
		}
	}
	return nil, err
}
