package cache_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/joho/godotenv"
	"github.com/stretchr/testify/suite"

	"github.com/gildas/go-cache"
	"github.com/gildas/go-errors"
	"github.com/gildas/go-logger"
)

type CacheSuite struct {
	suite.Suite
	Name   string
	Logger *logger.Logger
	Start  time.Time
}

func TestCacheSuite(t *testing.T) {
	suite.Run(t, new(CacheSuite))
}

// *****************************************************************************
// Suite Tools

func (suite *CacheSuite) SetupSuite() {
	_ = godotenv.Load()
	suite.Name = strings.TrimSuffix(reflect.TypeOf(suite).Elem().Name(), "Suite")
	suite.Logger = logger.Create("test",
		&logger.FileStream{
			Path:         fmt.Sprintf("./log/test-%s.log", strings.ToLower(suite.Name)),
			Unbuffered:   true,
			SourceInfo:   true,
			FilterLevels: logger.NewLevelSet(logger.TRACE),
		},
	).Child("test", "test")
	suite.Logger.Infof("Suite Start: %s %s", suite.Name, strings.Repeat("=", 80-14-len(suite.Name)))

	err := os.MkdirAll("./tmp", 0755)
	suite.Require().Nilf(err, "Failed creating tmp directory, err=%+v", err)
}

func (suite *CacheSuite) TearDownSuite() {
	suite.Logger.Debugf("Tearing down")
	if suite.T().Failed() {
		suite.Logger.Warnf("At least one test failed, we are not cleaning")
		suite.T().Log("At least one test failed, we are not cleaning")
	} else {
		suite.Logger.Infof("All tests succeeded, we are cleaning")
		cache := cache.New[User]("test", cache.CacheOptionPersistent)
		err := cache.Clear()
		suite.Require().NoErrorf(err, "Failed to clear the cache, err=%+v", err)
		cacheFolder, _ := os.UserCacheDir()
		cacheFolder = filepath.Join(cacheFolder, "test")
		_, err = os.ReadDir(cacheFolder)
		suite.Require().True(os.IsNotExist(err), "Cache folder %s is not empty", cacheFolder)
	}
	suite.Logger.Infof("Suite End: %s %s", suite.Name, strings.Repeat("=", 80-12-len(suite.Name)))

	suite.Logger.Infof("Closed the Test WEB Server")
	suite.Logger.Close()
}

func (suite *CacheSuite) BeforeTest(suiteName, testName string) {
	suite.Logger.Infof("Test Start: %s %s", testName, strings.Repeat("-", 80-13-len(testName)))
	suite.Start = time.Now()
}

func (suite *CacheSuite) AfterTest(suiteName, testName string) {
	duration := time.Since(suite.Start)
	if suite.T().Failed() {
		suite.Logger.Errorf("Test %s failed", testName)
	}
	suite.Logger.Record("duration", duration.String()).Infof("Test End: %s %s", testName, strings.Repeat("-", 80-11-len(testName)))
}

// *****************************************************************************

type User struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// GetID gets the ID of the User
//
// implements core.Identifiable
func (user User) GetID() uuid.UUID {
	return user.ID
}

// GetName gets the Name of the User
//
// implements core.Named
func (user User) GetName() string {
	return user.Name
}

type StringIDUser struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// GetID gets the ID of the User
//
// implements core.StringIdentifiable
func (user StringIDUser) GetID() string {
	return user.ID
}

type BogusUser struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

func (suite *CacheSuite) TestCanCacheStuff() {
	cache := cache.New[User]("test")
	defer func() { _ = cache.Clear() }()
	user := User{ID: uuid.New(), Name: "Joe"}
	_ = cache.Set(user)

	cached, err := cache.Get(user.GetID().String())
	suite.Require().NoError(err, "Failed to get cached user: %+v", err)
	suite.Require().NotNil(cached, "Cached User is nil")
	suite.Assert().Equal(user, *cached, "User and Cached User are different")
}

func (suite *CacheSuite) TestCanCacheStuffWithStringID() {
	cache := cache.New[StringIDUser]("test")
	defer func() { _ = cache.Clear() }()
	user := StringIDUser{ID: "1234", Name: "Joe"}
	_ = cache.Set(user)

	cached, err := cache.Get(user.GetID())
	suite.Require().NoError(err, "Failed to get cached user: %+v", err)
	suite.Require().NotNil(cached, "Cached User is nil")
	suite.Assert().Equal(user, *cached, "User and Cached User are different")
}

func (suite *CacheSuite) TestCanCacheStuffWithKey() {
	cache := cache.New[User]("test")
	defer func() { _ = cache.Clear() }()
	user := User{ID: uuid.New(), Name: "Joe"}
	_ = cache.Set(user, "me")

	cached, err := cache.Get(user.GetID().String())
	suite.Require().NoError(err, "Failed to get cached user: %+v", err)
	suite.Require().NotNil(cached, "Cached User is nil")
	suite.Assert().Equal(user, *cached, "User and Cached User are different")

	cached, err = cache.Get("me")
	suite.Require().NoError(err, "Failed to get cached user: %+v", err)
	suite.Require().NotNil(cached, "Cached User is nil")
	suite.Assert().Equal(user, *cached, "User and Cached User are different")
}

func (suite *CacheSuite) TestCanCacheStuffWithExpiration() {
	cache := cache.New[User]("test").WithExpiration(250 * time.Millisecond)
	defer func() { _ = cache.Clear() }()
	user := User{ID: uuid.New(), Name: "Joe"}
	_ = cache.Set(user)

	cached, err := cache.Get(user.GetID().String())
	suite.Require().NoError(err, "Failed to get cached user: %+v", err)
	suite.Require().NotNil(cached, "Cached User is nil")
	suite.Assert().Equal(user, *cached, "User and Cached User are different")

	time.Sleep(500 * time.Millisecond)
	cached, err = cache.Get(user.GetID().String())
	suite.Require().Error(err, "Getting a cached user that should have expired did not fail")
	suite.Require().Nil(cached, "Cached User is not nil")
	suite.Assert().ErrorIs(err, errors.NotFound, "Getting a cached user that should have expired did not fail with NotFound but with %+v", err)
	var detailedError *errors.Error
	suite.Require().True(errors.As(err, &detailedError), "Getting a cached user that should have expired did not fail with a detailed error")
	suite.Assert().Equal("key", detailedError.What)
	suite.Assert().Equal(user.GetID().String(), detailedError.Value)
}

func (suite *CacheSuite) TestCanCacheStuffWithCustomExpiration() {
	cache := cache.New[User]("test").WithExpiration(250 * time.Millisecond)
	defer func() { _ = cache.Clear() }()
	user := User{ID: uuid.New(), Name: "Joe"}
	_ = cache.SetWithExpiration(user, 750*time.Millisecond)

	cached, err := cache.Get(user.GetID().String())
	suite.Require().NoError(err, "Failed to get cached user: %+v", err)
	suite.Require().NotNil(cached, "Cached User is nil")
	suite.Assert().Equal(user, *cached, "User and Cached User are different")

	time.Sleep(500 * time.Millisecond)
	cached, err = cache.Get(user.GetID().String())
	suite.Require().NoError(err, "Failed to get cached user: %+v", err)
	suite.Require().NotNil(cached, "Cached User is nil")
	suite.Assert().Equal(user, *cached, "User and Cached User are different")

	time.Sleep(500 * time.Millisecond)
	cached, err = cache.Get(user.GetID().String())
	suite.Require().Error(err, "Getting a cached user that should have expired did not fail")
	suite.Require().Nil(cached, "Cached User is not nil")
	suite.Assert().ErrorIs(err, errors.NotFound, "Getting a cached user that should have expired did not fail with NotFound but with %+v", err)
	var detailedError *errors.Error
	suite.Require().True(errors.As(err, &detailedError), "Getting a cached user that should have expired did not fail with a detailed error")
	suite.Assert().Equal("key", detailedError.What)
	suite.Assert().Equal(user.GetID().String(), detailedError.Value)
}

func (suite *CacheSuite) TestCanCacheStuffWithPersistence() {
	firstCache := cache.New[User]("test", cache.CacheOptionPersistent)
	user := User{ID: uuid.New(), Name: "Joe"}
	err := firstCache.Set(user)
	suite.Require().NoError(err, "Failed to set cached user: %+v", err)

	secondCache := cache.New[User]("test", cache.CacheOptionPersistent)
	cached, err := secondCache.Get(user.GetID().String())
	suite.Require().NoError(err, "Failed to get cached user: %+v", err)
	suite.Require().NotNil(cached, "Cached User is nil")
	suite.Assert().Equal(user, *cached, "User and Cached User are different")
}

func (suite *CacheSuite) TestCanCacheStuffWithPersistenceAndExpiration() {
	firstCache := cache.New[User]("test", cache.CacheOptionPersistent).WithExpiration(250 * time.Millisecond)
	user := User{ID: uuid.New(), Name: "Joe"}
	err := firstCache.Set(user)
	suite.Require().NoError(err, "Failed to set cached user: %+v", err)

	secondCache := cache.New[User]("test", cache.CacheOptionPersistent).WithExpiration(250 * time.Millisecond)
	cached, err := secondCache.Get(user.GetID().String())
	suite.Require().NoError(err, "Failed to get cached user: %+v", err)
	suite.Require().NotNil(cached, "Cached User is nil")
	suite.Assert().Equal(user, *cached, "User and Cached User are different")

	time.Sleep(500 * time.Millisecond)
	cached, err = secondCache.Get(user.GetID().String())
	suite.Require().Error(err, "Getting a cached user that should have expired did not fail")
	suite.Require().Nil(cached, "Cached User is not nil")
	suite.Assert().ErrorIs(err, errors.NotFound, "Getting a cached user that should have expired did not fail with NotFound but with %+v", err)
	var detailedError *errors.Error
	suite.Require().True(errors.As(err, &detailedError), "Getting a cached user that should have expired did not fail with a detailed error")
	suite.Assert().Equal("key", detailedError.What)
	suite.Assert().Equal(user.GetID().String(), detailedError.Value)
}

func (suite *CacheSuite) TestShouldExpirePersistedStuffInNewCache() {
	firstCache := cache.New[User]("test", cache.CacheOptionPersistent).WithExpiration(250 * time.Millisecond)
	user := User{ID: uuid.New(), Name: "Joe"}
	err := firstCache.Set(user)
	suite.Require().NoError(err, "Failed to set cached user: %+v", err)

	time.Sleep(500 * time.Millisecond)

	// A new cache (like a new process) must not return the expired record it reads from the disk
	secondCache := cache.New[User]("test", cache.CacheOptionPersistent).WithExpiration(250 * time.Millisecond)
	cached, err := secondCache.Get(user.GetID().String())
	suite.Require().Error(err, "Getting a persisted user that should have expired did not fail")
	suite.Require().Nil(cached, "Cached User is not nil")
	suite.Assert().ErrorIs(err, errors.NotFound, "Getting a persisted user that should have expired did not fail with NotFound but with %+v", err)

	// The expired record must have been removed from the disk
	cacheFolder, _ := os.UserCacheDir()
	filename := filepath.Join(cacheFolder, "test", uuid.NewSHA1(uuid.Nil, []byte(user.GetID().String())).String())
	_, err = os.Stat(filename)
	suite.Assert().Truef(os.IsNotExist(err), "The expired record %s was not removed from the disk", filename)
}

func (suite *CacheSuite) TestShouldRemoveExpiredStuffFromDisk() {
	firstCache := cache.New[User]("test", cache.CacheOptionPersistent).WithExpiration(250 * time.Millisecond)
	user := User{ID: uuid.New(), Name: "Joe"}
	err := firstCache.Set(user)
	suite.Require().NoError(err, "Failed to set cached user: %+v", err)

	time.Sleep(500 * time.Millisecond)

	// The record is expired in memory, the record on the disk must be removed too
	_, err = firstCache.Get(user.GetID().String())
	suite.Require().ErrorIs(err, errors.NotFound)

	secondCache := cache.New[User]("test", cache.CacheOptionPersistent)
	cached, err := secondCache.Get(user.GetID().String())
	suite.Require().Error(err, "The expired record was still on the disk")
	suite.Require().Nil(cached, "Cached User is not nil")
}

func (suite *CacheSuite) TestCanCacheStuffWithEncryption() {
	encryptionKey := []byte("@v3ry#S3cr3tK3y!")
	firstCache := cache.New[User]("test", cache.CacheOptionPersistent).WithEncryptionKey(encryptionKey)
	user := User{ID: uuid.New(), Name: "Joe"}
	err := firstCache.Set(user)
	suite.Require().NoError(err, "Failed to set cached user: %+v", err)

	secondCache := cache.New[User]("test").WithEncryptionKey(encryptionKey)
	cached, err := secondCache.Get(user.GetID().String())
	suite.Require().NoError(err, "Failed to get cached user: %+v", err)
	suite.Require().NotNil(cached, "Cached User is nil")
	suite.Assert().Equal(user, *cached, "User and Cached User are different")
}

func (suite *CacheSuite) TestShouldFailWithoutKeys() {
	cache := cache.New[BogusUser]("test", cache.CacheOptionPersistent)
	user := BogusUser{ID: uuid.New(), Name: "Joe"}
	err := cache.Set(user)
	suite.Require().Error(err, "Setting a cached user without a key should have failed")
	suite.Assert().ErrorIs(err, errors.ArgumentMissing, "Getting a cached user that should have expired did not fail with ArgumentMissing but with %+v", err)
	var detailedError *errors.Error
	suite.Require().True(errors.As(err, &detailedError), "Getting a cached user that should have expired did not fail with a detailed error")
	suite.Assert().Equal("key", detailedError.What)
}

func (suite *CacheSuite) TestShouldFailToGetUnknownStuff() {
	cache := cache.New[User]("test")
	defer func() { _ = cache.Clear() }()
	id := uuid.New()

	cached, err := cache.Get(id.String())
	suite.Require().Error(err, "Getting a cached user that should have expired did not fail")
	suite.Require().Nil(cached, "Cached User is not nil")
	suite.Assert().ErrorIs(err, errors.NotFound, "Getting a cached user that should have expired did not fail with NotFound but with %+v", err)
	var detailedError *errors.Error
	suite.Require().True(errors.As(err, &detailedError), "Getting a cached user that should have expired did not fail with a detailed error")
	suite.Assert().Equal("key", detailedError.What)
	suite.Assert().Equal(id.String(), detailedError.Value)
}

func (suite *CacheSuite) TestShouldFailWithInvalidEncyptionKey() {
	encryptionKey := []byte("@v3ry#S3cr3tK3y!")
	firstCache := cache.New[User]("test", cache.CacheOptionPersistent).WithEncryptionKey(encryptionKey)
	user := User{ID: uuid.New(), Name: "Joe"}
	err := firstCache.Set(user)
	suite.Require().NoError(err, "Failed to set cached user: %+v", err)

	encryptionKey = []byte("test")
	secondCache := cache.New[User]("test", cache.CacheOptionPersistent).WithEncryptionKey(encryptionKey)
	err = secondCache.Set(user)
	suite.Require().Error(err, "Setting a cached user with an encryption key should have failed")

	thirdCache := cache.New[User]("test", cache.CacheOptionPersistent).WithEncryptionKey(encryptionKey)
	cached, err := thirdCache.Get(user.GetID().String())
	suite.Require().Error(err, "Getting a cached user that should have expired did not fail")
	suite.Require().Nil(cached, "Cached User is not nil")
}

func (suite *CacheSuite) TestShouldBeThreadSafe() {
	const (
		writers    = 8
		readers    = 8
		iterations = 200
	)
	encryptionKey := []byte("@v3ry#S3cr3tK3y!")
	name := "test-concurrency"
	key := "concurrent-key"
	writer := cache.New[User](name, cache.CacheOptionPersistent).WithEncryptionKey(encryptionKey).WithExpiration(time.Minute)
	defer func() { _ = writer.Clear() }()

	// Values of different lengths, so torn or interleaved writes show up as corrupted files
	values := make([]User, writers)
	for i := range values {
		values[i] = User{ID: uuid.New(), Name: strings.Repeat(fmt.Sprintf("%d", i), 10+i*100)}
	}
	isValid := func(user User) bool {
		for _, value := range values {
			if value == user {
				return true
			}
		}
		return false
	}
	suite.Require().NoError(writer.Set(values[0], key))

	var wg sync.WaitGroup
	errs := make(chan error, writers*iterations+readers*iterations)

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				if err := writer.SetWithExpiration(values[w], time.Minute, key); err != nil {
					errs <- fmt.Errorf("writer %d: failed to set: %w", w, err)
				}
				if cached, err := writer.Get(key); err != nil {
					errs <- fmt.Errorf("writer %d: failed to get from memory: %w", w, err)
				} else if !isValid(*cached) {
					errs <- fmt.Errorf("writer %d: got an invalid value from memory", w)
				}
			}
		}(w)
	}
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func(r int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				// A new cache instance reads from the disk, like another process would
				reader := cache.New[User](name, cache.CacheOptionPersistent).WithEncryptionKey(encryptionKey)
				cached, err := reader.Get(key)
				if err != nil {
					errs <- fmt.Errorf("reader %d: failed to get from disk: %w", r, err)
					continue
				}
				if !isValid(*cached) {
					errs <- fmt.Errorf("reader %d: got an invalid value from disk", r)
				}
			}
		}(r)
	}
	wg.Wait()
	close(errs)

	failures := 0
	for err := range errs {
		if failures < 5 {
			suite.T().Log(err)
		}
		failures++
	}
	suite.Assert().Zero(failures, "%d concurrent operations failed", failures)
}
