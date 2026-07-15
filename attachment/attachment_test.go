package attachment

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

var (
	replacements = []string{
		"image1.jpg",
		"images/image2.jpg",
		"../image3.jpg",
	}
)

type bufferCloser struct {
	*bytes.Buffer
}

func (bufferCloser) Close() error { return nil }

type virtualOpener struct {
	PathToBuf map[string]*bufferCloser
}

func (o *virtualOpener) Open(name string) (io.ReadCloser, error) {
	if buf, ok := o.PathToBuf[name]; ok {
		return buf, nil
	}
	return nil, os.ErrNotExist
}

func TestPrepareAttachmentsWithWorkDirBase(t *testing.T) {

	testingOpener := &virtualOpener{
		PathToBuf: map[string]*bufferCloser{
			"image1.jpg":        {bytes.NewBuffer(nil)},
			"images/image2.jpg": {bytes.NewBuffer(nil)},
			"../image3.jpg":     {bytes.NewBuffer(nil)},
		},
	}

	attaches, err := prepareAttachments(testingOpener, ".", replacements)
	t.Logf("attaches: %v", err)
	if err != nil {
		println(err.Error())
		t.Fatal(err)
	}

	assert.Equal(t, "image1.jpg", attaches[0].Name)
	assert.Equal(t, "image1.jpg", attaches[0].Replace)

	assert.Equal(t, "images/image2.jpg", attaches[1].Name)
	assert.Equal(t, "images/image2.jpg", attaches[1].Replace)

	assert.Equal(t, "../image3.jpg", attaches[2].Name)
	assert.Equal(t, "../image3.jpg", attaches[2].Replace)

	assert.Equal(t, len(attaches), 3)
}

func TestPrepareAttachmentsWithSubDirBase(t *testing.T) {

	testingOpener := &virtualOpener{
		PathToBuf: map[string]*bufferCloser{
			"a/b/image1.jpg":        {bytes.NewBuffer(nil)},
			"a/b/images/image2.jpg": {bytes.NewBuffer(nil)},
			"a/image3.jpg":          {bytes.NewBuffer(nil)},
		},
	}

	attaches, err := prepareAttachments(testingOpener, "a/b", replacements)
	if err != nil {
		t.Fatal(err)
	}
	assert.Equal(t, "image1.jpg", attaches[0].Name)
	assert.Equal(t, "image1.jpg", attaches[0].Replace)

	assert.Equal(t, "images/image2.jpg", attaches[1].Name)
	assert.Equal(t, "images/image2.jpg", attaches[1].Replace)

	assert.Equal(t, "../image3.jpg", attaches[2].Name)
	assert.Equal(t, "../image3.jpg", attaches[2].Replace)

	assert.Equal(t, len(attaches), 3)
}

func TestCompileAttachmentLinksPreservesRIFilename(t *testing.T) {
	link := "/download/attachments/123/mermaid-01.svg?api=v2&version=1"
	attachment := Attachment{
		Replace: "mermaid-01.svg",
		Link:    link,
	}
	markdown := []byte(
		`<ac:parameter ac:name="name"><ri:attachment ri:filename="mermaid-01.svg" /></ac:parameter>` +
			"\n\n![](mermaid-01.svg)",
	)

	got := string(CompileAttachmentLinks(markdown, []Attachment{attachment}))
	compiledLink := parseAttachmentLink(link)

	assert.Contains(t, got, `ri:filename="mermaid-01.svg"`)
	assert.NotContains(t, got, `ri:filename="`+compiledLink+`"`)
	assert.Contains(t, got, `![](`+compiledLink+`)`)
}

func TestCompileAttachmentLinksPreservesNestedRIFilename(t *testing.T) {
	markdown := []byte(`<ri:attachment ri:filename="diagram.svg"><ri:page ri:content-title="Architecture" /></ri:attachment>`)
	attachments := []Attachment{{Replace: "diagram.svg", Link: "/download/attachments/1/diagram.svg"}}

	got := string(CompileAttachmentLinks(markdown, attachments))
	assert.Equal(t, string(markdown), got)
}
