// packcrx packs a Chrome/Edge extension folder into a signed CRX3 file so
// the installer can register it as an external extension (the browser then
// offers one-click enable). Usage:
//
//	go run ./tools/packcrx <extension-dir> <out.crx> <out-id.txt> [key.pem]
//
// If the key file does not exist a new RSA key is generated and saved there.
// Keep the key private: it defines the extension ID.
package main

import (
	"archive/zip"
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if len(os.Args) < 4 {
		fmt.Fprintln(os.Stderr, "usage: packcrx <extension-dir> <out.crx> <out-id.txt> [key.pem]")
		os.Exit(2)
	}
	extDir, outCrx, outID := os.Args[1], os.Args[2], os.Args[3]
	keyPath := ""
	if len(os.Args) > 4 {
		keyPath = os.Args[4]
	}

	key, err := loadOrCreateKey(keyPath)
	if err != nil {
		fatal(err)
	}
	zipBytes, err := zipDir(extDir)
	if err != nil {
		fatal(err)
	}
	crx, id, err := buildCRX3(key, zipBytes)
	if err != nil {
		fatal(err)
	}
	if err := os.WriteFile(outCrx, crx, 0o644); err != nil {
		fatal(err)
	}
	if err := os.WriteFile(outID, []byte(id), 0o644); err != nil {
		fatal(err)
	}
	fmt.Printf("packed %s (%d bytes), extension id %s\n", outCrx, len(crx), id)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "packcrx:", err)
	os.Exit(1)
}

func loadOrCreateKey(path string) (*rsa.PrivateKey, error) {
	if path != "" {
		if b, err := os.ReadFile(path); err == nil {
			block, _ := pem.Decode(b)
			if block == nil {
				return nil, fmt.Errorf("bad key file %s", path)
			}
			return x509.ParsePKCS1PrivateKey(block.Bytes)
		}
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	if path != "" {
		_ = os.MkdirAll(filepath.Dir(path), 0o700)
		b := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
		if err := os.WriteFile(path, b, 0o600); err != nil {
			return nil, err
		}
	}
	return key, nil
}

func zipDir(dir string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		w, err := zw.Create(filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	})
	if err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// --- minimal protobuf encoding (varint + length-delimited fields) ---

func pbVarint(n uint64) []byte {
	var out []byte
	for n >= 0x80 {
		out = append(out, byte(n)|0x80)
		n >>= 7
	}
	return append(out, byte(n))
}

func pbBytes(field int, data []byte) []byte {
	out := pbVarint(uint64(field<<3 | 2))
	out = append(out, pbVarint(uint64(len(data)))...)
	return append(out, data...)
}

func buildCRX3(key *rsa.PrivateKey, zipBytes []byte) ([]byte, string, error) {
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, "", err
	}
	pubHash := sha256.Sum256(pubDER)
	crxID := pubHash[:16]

	// SignedData { bytes crx_id = 1 }
	signedData := pbBytes(1, crxID)

	// Signature over: "CRX3 SignedData\0" + le32(len(signedData)) + signedData + zip
	var toSign bytes.Buffer
	toSign.WriteString("CRX3 SignedData\x00")
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(signedData)))
	toSign.Write(lenBuf[:])
	toSign.Write(signedData)
	toSign.Write(zipBytes)
	digest := sha256.Sum256(toSign.Bytes())
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return nil, "", err
	}

	// AsymmetricKeyProof { bytes public_key = 1; bytes signature = 2 }
	proof := append(pbBytes(1, pubDER), pbBytes(2, sig)...)
	// CrxFileHeader { repeated AsymmetricKeyProof sha256_with_rsa = 2; bytes signed_header_data = 10000 }
	header := append(pbBytes(2, proof), pbBytes(10000, signedData)...)

	var out bytes.Buffer
	out.WriteString("Cr24")
	_ = binary.Write(&out, binary.LittleEndian, uint32(3))
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(header)))
	out.Write(header)
	out.Write(zipBytes)

	// Extension ID: crx_id nibbles mapped to a-p.
	var id strings.Builder
	for _, b := range crxID {
		id.WriteByte('a' + (b >> 4))
		id.WriteByte('a' + (b & 0x0f))
	}
	return out.Bytes(), id.String(), nil
}
