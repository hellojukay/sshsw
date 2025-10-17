package crypto

import (
    "crypto/aes"
    "crypto/cipher"
    "crypto/rand"
    "encoding/base64"
    "encoding/json"
    "errors"
    "io"

    "golang.org/x/crypto/scrypt"
)

// KDFParams defines parameters used for scrypt key derivation.
type KDFParams struct {
    N    int    `json:"n"`
    R    int    `json:"r"`
    P    int    `json:"p"`
    Salt string `json:"salt"` // base64 encoded
}

// Envelope holds AES-GCM nonce and ciphertext in base64.
type Envelope struct {
    Nonce  string `json:"nonce"`
    Cipher string `json:"cipher"`
}

// DefaultKDFParams returns recommended scrypt parameters with random 32-byte salt.
func DefaultKDFParams() (KDFParams, error) {
    salt := make([]byte, 32)
    if _, err := io.ReadFull(rand.Reader, salt); err != nil {
        return KDFParams{}, err
    }
    return KDFParams{N: 1 << 15, R: 8, P: 1, Salt: base64.StdEncoding.EncodeToString(salt)}, nil
}

// DeriveKey derives a 32-byte key using scrypt with given params.
func DeriveKey(password string, params KDFParams) ([]byte, error) {
    salt, err := base64.StdEncoding.DecodeString(params.Salt)
    if err != nil {
        return nil, err
    }
    key, err := scrypt.Key([]byte(password), salt, params.N, params.R, params.P, 32)
    if err != nil {
        return nil, err
    }
    return key, nil
}

// Encrypt performs AES-256-GCM encryption on plaintext and returns the envelope.
func Encrypt(key, plaintext, aad []byte) (Envelope, error) {
    block, err := aes.NewCipher(key)
    if err != nil {
        return Envelope{}, err
    }
    gcm, err := cipher.NewGCM(block)
    if err != nil {
        return Envelope{}, err
    }
    nonce := make([]byte, gcm.NonceSize())
    if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
        return Envelope{}, err
    }
    ct := gcm.Seal(nil, nonce, plaintext, aad)
    return Envelope{
        Nonce:  base64.StdEncoding.EncodeToString(nonce),
        Cipher: base64.StdEncoding.EncodeToString(ct),
    }, nil
}

// Decrypt performs AES-256-GCM decryption on envelope and returns plaintext.
func Decrypt(key []byte, env Envelope, aad []byte) ([]byte, error) {
    nonce, err := base64.StdEncoding.DecodeString(env.Nonce)
    if err != nil {
        return nil, err
    }
    ct, err := base64.StdEncoding.DecodeString(env.Cipher)
    if err != nil {
        return nil, err
    }
    block, err := aes.NewCipher(key)
    if err != nil {
        return nil, err
    }
    gcm, err := cipher.NewGCM(block)
    if err != nil {
        return nil, err
    }
    pt, err := gcm.Open(nil, nonce, ct, aad)
    if err != nil {
        return nil, errors.New("认证失败或密码错误")
    }
    return pt, nil
}

// MarshalEnvelope encodes envelope to JSON bytes.
func MarshalEnvelope(env Envelope) ([]byte, error) {
    return json.Marshal(env)
}

// UnmarshalEnvelope decodes JSON bytes to envelope.
func UnmarshalEnvelope(b []byte) (Envelope, error) {
    var env Envelope
    err := json.Unmarshal(b, &env)
    return env, err
}