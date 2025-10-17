package store

import (
    "encoding/json"
    "errors"
    "fmt"

    bolt "go.etcd.io/bbolt"

    icrypto "sshsw/internal/crypto"
)

const (
    bucketMeta     = "meta"
    bucketSessions = "sessions"
    verifyAAD      = "sshsw-meta-verify"
    verifyPlain    = "sshsw-verify-v1"
)

type Store struct {
    db   *bolt.DB
    key  []byte
    kdf  icrypto.KDFParams
    open bool
}

type Session struct {
    Alias        string `json:"alias"`
    Host         string `json:"host"`
    Port         int    `json:"port"`
    User         string `json:"user"`
    Password     string `json:"password,omitempty"`
    IdentityFile string `json:"identity_file,omitempty"`
}

func Open(path string) (*Store, error) {
    db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: 0})
    if err != nil {
        return nil, err
    }
    s := &Store{db: db, open: true}
    // Ensure buckets
    if err := db.Update(func(tx *bolt.Tx) error {
        if _, e := tx.CreateBucketIfNotExists([]byte(bucketMeta)); e != nil {
            return e
        }
        if _, e := tx.CreateBucketIfNotExists([]byte(bucketSessions)); e != nil {
            return e
        }
        return nil
    }); err != nil {
        _ = db.Close()
        return nil, err
    }
    return s, nil
}

func (s *Store) Close() error {
    if s.open {
        s.open = false
        return s.db.Close()
    }
    return nil
}

// IsInitialized checks whether the store has KDF parameters and a verify envelope.
func (s *Store) IsInitialized() (bool, error) {
    var ok bool
    err := s.db.View(func(tx *bolt.Tx) error {
        mb := tx.Bucket([]byte(bucketMeta))
        if mb == nil {
            ok = false
            return nil
        }
        kdfBytes := mb.Get([]byte("kdf"))
        verifyBytes := mb.Get([]byte("verify"))
        ok = (kdfBytes != nil && verifyBytes != nil)
        return nil
    })
    return ok, err
}

// Init sets up KDF parameters and writes a verification record encrypted by the password key.
func (s *Store) Init(password string) error {
    params, err := icrypto.DefaultKDFParams()
    if err != nil {
        return err
    }
    key, err := icrypto.DeriveKey(password, params)
    if err != nil {
        return err
    }
    env, err := icrypto.Encrypt(key, []byte(verifyPlain), []byte(verifyAAD))
    if err != nil {
        return err
    }
    envBytes, err := icrypto.MarshalEnvelope(env)
    if err != nil {
        return err
    }
    paramsBytes, err := json.Marshal(params)
    if err != nil {
        return err
    }
    return s.db.Update(func(tx *bolt.Tx) error {
        mb := tx.Bucket([]byte(bucketMeta))
        if err := mb.Put([]byte("kdf"), paramsBytes); err != nil {
            return err
        }
        if err := mb.Put([]byte("verify"), envBytes); err != nil {
            return err
        }
        return nil
    })
}

// Unlock verifies password and stores derived key in memory for subsequent operations.
func (s *Store) Unlock(password string) error {
    var params icrypto.KDFParams
    var env icrypto.Envelope
    if err := s.db.View(func(tx *bolt.Tx) error {
        mb := tx.Bucket([]byte(bucketMeta))
        kdfBytes := mb.Get([]byte("kdf"))
        if kdfBytes == nil {
            return errors.New("数据库未初始化，请先运行 sshsw init")
        }
        if err := json.Unmarshal(kdfBytes, &params); err != nil {
            return err
        }
        envBytes := mb.Get([]byte("verify"))
        if envBytes == nil {
            return errors.New("数据库损坏：缺少 verify")
        }
        var err error
        env, err = icrypto.UnmarshalEnvelope(envBytes)
        return err
    }); err != nil {
        return err
    }

    key, err := icrypto.DeriveKey(password, params)
    if err != nil {
        return err
    }
    pt, err := icrypto.Decrypt(key, env, []byte(verifyAAD))
    if err != nil {
        return err
    }
    if string(pt) != verifyPlain {
        return errors.New("密码校验失败")
    }
    s.key = key
    s.kdf = params
    return nil
}

func (s *Store) ensureUnlocked() error {
    if len(s.key) == 0 {
        return errors.New("未解锁数据库：请先调用 Unlock")
    }
    return nil
}

// PutSession stores an encrypted session under alias.
func (s *Store) PutSession(alias string, sess Session) error {
    if err := s.ensureUnlocked(); err != nil {
        return err
    }
    b, err := json.Marshal(sess)
    if err != nil {
        return err
    }
    env, err := icrypto.Encrypt(s.key, b, []byte(fmt.Sprintf("sess:%s", alias)))
    if err != nil {
        return err
    }
    envBytes, err := icrypto.MarshalEnvelope(env)
    if err != nil {
        return err
    }
    return s.db.Update(func(tx *bolt.Tx) error {
        sb := tx.Bucket([]byte(bucketSessions))
        return sb.Put([]byte(alias), envBytes)
    })
}

// GetSession retrieves and decrypts a session by alias.
func (s *Store) GetSession(alias string) (Session, error) {
    if err := s.ensureUnlocked(); err != nil {
        return Session{}, err
    }
    var envBytes []byte
    if err := s.db.View(func(tx *bolt.Tx) error {
        sb := tx.Bucket([]byte(bucketSessions))
        envBytes = sb.Get([]byte(alias))
        if envBytes == nil {
            return errors.New("未找到指定别名")
        }
        return nil
    }); err != nil {
        return Session{}, err
    }
    env, err := icrypto.UnmarshalEnvelope(envBytes)
    if err != nil {
        return Session{}, err
    }
    b, err := icrypto.Decrypt(s.key, env, []byte(fmt.Sprintf("sess:%s", alias)))
    if err != nil {
        return Session{}, err
    }
    var sess Session
    if err := json.Unmarshal(b, &sess); err != nil {
        return Session{}, err
    }
    return sess, nil
}

// ListAliases lists all session aliases.
func (s *Store) ListAliases() ([]string, error) {
    if err := s.ensureUnlocked(); err != nil {
        return nil, err
    }
    var aliases []string
    err := s.db.View(func(tx *bolt.Tx) error {
        sb := tx.Bucket([]byte(bucketSessions))
        return sb.ForEach(func(k, v []byte) error {
            aliases = append(aliases, string(k))
            return nil
        })
    })
    return aliases, err
}

// DeleteSession removes one alias.
func (s *Store) DeleteSession(alias string) error {
    if err := s.ensureUnlocked(); err != nil {
        return err
    }
    return s.db.Update(func(tx *bolt.Tx) error {
        sb := tx.Bucket([]byte(bucketSessions))
        return sb.Delete([]byte(alias))
    })
}