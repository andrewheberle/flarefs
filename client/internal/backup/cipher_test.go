package backup

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	flarefsv1 "github.com/andrewheberle/flarefs/client/internal/gen/flarefs/v1"
	"google.golang.org/protobuf/proto"
)

// sealedVectors is server/test/sealed-vectors.json: what the server's own
// code sealed, which the server's tests open too, so the two can't drift
// apart.
type sealedVectors struct {
	MasterKey   string
	MasterKeyID string
	VolumeKey   struct {
		ID      string
		Wrapped []byte
	}
	Records []struct {
		Label, Key    string
		Value, Sealed []byte
	}
	Chunk struct {
		SHA256, Name    string
		Content, Sealed []byte
	}
}

func readVectors(t *testing.T) (sealedVectors, MasterKey, *volumeCipher) {
	t.Helper()
	b, err := os.ReadFile("../../../server/test/sealed-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var v sealedVectors
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	master, err := ParseMasterKey(v.MasterKey)
	if err != nil {
		t.Fatal(err)
	}
	if master.ID() != v.MasterKeyID {
		t.Fatalf("the master key's ID is %s, want %s", master.ID(), v.MasterKeyID)
	}
	c, err := master.unwrap(wrappedKey{KeyID: v.VolumeKey.ID, MasterKeyID: v.MasterKeyID, Wrapped: v.VolumeKey.Wrapped})
	if err != nil {
		t.Fatal(err)
	}
	return v, master, c
}

func TestOpensWhatTheServerSealed(t *testing.T) {
	v, _, c := readVectors(t)
	for _, r := range v.Records {
		key := c.recordKey(r.Label)
		if got := hex.EncodeToString(key[:]); got != r.Key {
			t.Errorf("the record %q has the key %s, want %s", r.Label, got, r.Key)
		}
		got, err := c.openRecord(key, r.Sealed)
		if err != nil {
			t.Fatalf("opening the record %q: %v", r.Label, err)
		}
		want := &flarefsv1.ExportedRecord{}
		if err := proto.Unmarshal(r.Value, want); err != nil {
			t.Fatal(err)
		}
		if !proto.Equal(got, want) {
			t.Errorf("the record %q holds %v, want %v", r.Label, got, want)
		}
	}
	sum := sha256.Sum256(v.Chunk.Content)
	if hex.EncodeToString(sum[:]) != v.Chunk.SHA256 {
		t.Fatal("the vector's chunk doesn't match its hash")
	}
	if got := c.chunkName(sum).String(); got != v.Chunk.Name {
		t.Errorf("the chunk's name is %s, want %s", got, v.Chunk.Name)
	}
	if got, err := c.openChunk(sum, v.Chunk.Sealed); err != nil || !bytes.Equal(got, v.Chunk.Content) {
		t.Errorf("the chunk holds %q, %v, want %q", got, err, v.Chunk.Content)
	}
}

func TestRefusesWhatsDamaged(t *testing.T) {
	v, master, c := readVectors(t)
	r := v.Records[0]
	key := c.recordKey(r.Label)
	damaged := func(b []byte, at int) []byte {
		b = bytes.Clone(b)
		b[at] ^= 1
		return b
	}
	for name, sealed := range map[string][]byte{
		"empty": nil, "cut short": r.Sealed[:20], "another format": damaged(r.Sealed, 0),
		"a changed nonce": damaged(r.Sealed, 1), "a changed byte": damaged(r.Sealed, 15),
	} {
		if _, err := c.openRecord(key, sealed); err == nil {
			t.Errorf("a record opened: %s", name)
		}
	}
	if _, err := c.openRecord(c.recordKey("entry 3"), r.Sealed); err == nil {
		t.Error("a record opened as another")
	}
	if _, err := c.openChunk(sha256.Sum256([]byte("another")), v.Chunk.Sealed); err == nil {
		t.Error("a chunk opened as another")
	}
	for name, w := range map[string]wrappedKey{
		"cut short":        {KeyID: v.VolumeKey.ID, Wrapped: v.VolumeKey.Wrapped[:8]},
		"changed":          {KeyID: v.VolumeKey.ID, Wrapped: damaged(v.VolumeKey.Wrapped, 20)},
		"another Volume's": {KeyID: strings.Repeat("0", 32), Wrapped: v.VolumeKey.Wrapped},
	} {
		if _, err := master.unwrap(w); err == nil {
			t.Errorf("a wrapped key opened: %s", name)
		}
	}
}

// TestRefusesAChunkHoldingOtherContent checks that a chunk whose seal opens,
// but whose content isn't what its hash says, is refused.
func TestRefusesAChunkHoldingOtherContent(t *testing.T) {
	_, _, c := readVectors(t)
	content := []byte("a chunk's content")
	sum := sha256.Sum256(content)
	// Sealed as the server seals the chunk with this hash, whatever it holds.
	seal := func(content []byte) []byte {
		t.Helper()
		key, err := c.derive(chunkKeyInfo + string(sum[:]))
		if err != nil {
			t.Fatal(err)
		}
		aead, err := newAEAD(key)
		if err != nil {
			t.Fatal(err)
		}
		nonce := make([]byte, aead.NonceSize())
		return aead.Seal(append([]byte{sealedFormat}, nonce...), nonce, content, sum[:])
	}
	if got, err := c.openChunk(sum, seal(content)); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("the right content opens as %q, %v, want %q", got, err, content)
	}
	if got, err := c.openChunk(sum, seal([]byte("other content"))); err == nil {
		t.Errorf("a chunk holding other content opened: %q", got)
	}
}

func TestParseMasterKey(t *testing.T) {
	good := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
	k, err := ParseMasterKey(good)
	if err != nil {
		t.Fatal(err)
	}
	holder := struct{ master MasterKey }{k}
	for _, s := range []string{fmt.Sprintf("%v %+v %s", k, k, k), fmt.Sprintf("%#v", k), fmt.Sprintf("%v %+v", holder, holder), fmt.Sprintf("%#v", holder)} {
		if strings.Contains(s, "7 7 7") || strings.Contains(s, "0x7, 0x7") || !strings.Contains(s, k.ID()) {
			t.Errorf("it prints as %q", s)
		}
	}
	// The server takes it without its padding, so it's the same key here.
	if bare, err := ParseMasterKey(strings.TrimRight(good, "=")); err != nil || bare.ID() != k.ID() {
		t.Errorf("without padding it's %v, %v", bare, err)
	}
	for name, text := range map[string]string{
		"empty": "", "not base64": "not base64!", "too short": good[:40], "too long": base64.StdEncoding.EncodeToString(make([]byte, 33)), "with a space": " " + good,
	} {
		if _, err := ParseMasterKey(text); err == nil {
			t.Errorf("a key was taken: %s", name)
		} else if text != "" && strings.Contains(err.Error(), text) {
			t.Errorf("the error quotes the key: %v", err)
		}
	}
}
