package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
)

type KeyPair struct {
	PrivateKey *ecdh.PrivateKey
	PublicKey  *ecdh.PublicKey
}

type EncryptedMessage struct {
	Ciphertext      string `json:"ciphertext"`
	IV              string `json:"iv"`
	EphemeralPubKey string `json:"ephemeral_pub_key"`
}

func GenerateKeyPair() (*KeyPair, error) {
	curve := ecdh.X25519()
	privateKey, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}

	return &KeyPair{
		PrivateKey: privateKey,
		PublicKey:  privateKey.PublicKey(),
	}, nil
}

func EncryptMessage(plaintext string, recipientPublicKey *ecdh.PublicKey) (*EncryptedMessage, error) {
	curve := ecdh.X25519()
	ephemeralKey, err := curve.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}

	sharedSecret, err := ephemeralKey.ECDH(recipientPublicKey)
	if err != nil {
		return nil, err
	}

	derivedKey := sha256.Sum256(sharedSecret)

	block, err := aes.NewCipher(derivedKey[:])
	if err != nil {
		return nil, err
	}

	iv := make([]byte, aes.BlockSize)
	if _, err := io.ReadFull(rand.Reader, iv); err != nil {
		return nil, err
	}

	stream := cipher.NewCFBEncrypter(block, iv)
	ciphertext := make([]byte, len(plaintext))
	stream.XORKeyStream(ciphertext, []byte(plaintext))

	return &EncryptedMessage{
		Ciphertext:      base64.StdEncoding.EncodeToString(ciphertext),
		IV:              base64.StdEncoding.EncodeToString(iv),
		EphemeralPubKey: base64.StdEncoding.EncodeToString(ephemeralKey.PublicKey().Bytes()),
	}, nil
}

func DecryptMessage(encrypted *EncryptedMessage, privateKey *ecdh.PrivateKey) (string, error) {
	ciphertext, err := base64.StdEncoding.DecodeString(encrypted.Ciphertext)
	if err != nil {
		return "", err
	}

	iv, err := base64.StdEncoding.DecodeString(encrypted.IV)
	if err != nil {
		return "", err
	}

	ephemeralPubKeyBytes, err := base64.StdEncoding.DecodeString(encrypted.EphemeralPubKey)
	if err != nil {
		return "", err
	}

	curve := ecdh.X25519()
	ephemeralPubKey, err := curve.NewPublicKey(ephemeralPubKeyBytes)
	if err != nil {
		return "", err
	}

	sharedSecret, err := privateKey.ECDH(ephemeralPubKey)
	if err != nil {
		return "", err
	}

	derivedKey := sha256.Sum256(sharedSecret)

	block, err := aes.NewCipher(derivedKey[:])
	if err != nil {
		return "", err
	}

	if len(iv) != aes.BlockSize {
		return "", errors.New("invalid IV size")
	}

	stream := cipher.NewCFBDecrypter(block, iv)
	plaintext := make([]byte, len(ciphertext))
	stream.XORKeyStream(plaintext, ciphertext)

	return string(plaintext), nil
}

func SerializePublicKey(pubKey *ecdh.PublicKey) string {
	return base64.StdEncoding.EncodeToString(pubKey.Bytes())
}

func DeserializePublicKey(encoded string) (*ecdh.PublicKey, error) {
	keyBytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}

	curve := ecdh.X25519()
	return curve.NewPublicKey(keyBytes)
}

func SerializePrivateKey(privKey *ecdh.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(privKey.Bytes())
}

func DeserializePrivateKey(encoded string) (*ecdh.PrivateKey, error) {
	keyBytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}

	curve := ecdh.X25519()
	return curve.NewPrivateKey(keyBytes)
}
