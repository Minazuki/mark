package attachment

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/kovetskiy/mark/v16/confluence"
	"github.com/kovetskiy/mark/v16/vfs"
	"github.com/rs/zerolog/log"
)

const (
	AttachmentChecksumPrefix = `mark:checksum: `
)

type Attachment struct {
	ID        string
	Name      string
	Filename  string
	FileBytes []byte
	Checksum  string
	Link      string
	Width     string
	Height    string
	Replace   string
}

type Attacher interface {
	Attach(Attachment)
}

func ResolveAttachments(
	api *confluence.API,
	page *confluence.PageInfo,
	attachments []Attachment,
) ([]Attachment, error) {
	for i := range attachments {
		// Skip checksum computation if already set (e.g. by mermaid/d2 renderers
		// which use the source content as the stable checksum rather than the
		// rendered PNG bytes, which may be non-deterministic across environments).
		if attachments[i].Checksum != "" {
			continue
		}

		checksum, err := GetChecksum(bytes.NewReader(attachments[i].FileBytes))
		if err != nil {
			return nil, fmt.Errorf("unable to get checksum for attachment %q: %w", attachments[i].Name, err)
		}

		attachments[i].Checksum = checksum
	}

	remotes, err := api.GetAttachments(page.ID)
	if err != nil {
		return nil, fmt.Errorf("unable to get attachments for page %s: %w", page.ID, err)
	}

	existing := []Attachment{}
	creating := []Attachment{}
	updating := []Attachment{}
	for _, attachment := range attachments {
		var found bool
		var same bool
		for _, remote := range remotes {
			if remote.Filename == attachment.Filename {
				same = attachment.Checksum == strings.TrimPrefix(
					remote.Metadata.Comment,
					AttachmentChecksumPrefix,
				)

				attachment.ID = remote.ID
				attachment.Link = path.Join(
					remote.Links.Context,
					remote.Links.Download,
				)

				found = true

				break
			}
		}

		if found {
			if same {
				existing = append(existing, attachment)
			} else {
				updating = append(updating, attachment)
			}
		} else {
			creating = append(creating, attachment)
		}
	}

	for i, attachment := range creating {
		log.Info().Msgf("creating attachment: %q", attachment.Name)

		info, err := api.CreateAttachment(
			page.ID,
			attachment.Filename,
			AttachmentChecksumPrefix+attachment.Checksum,
			bytes.NewReader(attachment.FileBytes),
		)
		if err != nil {
			return nil, fmt.Errorf("unable to create attachment %q: %w", attachment.Name, err)
		}

		attachment.ID = info.ID
		attachment.Link = path.Join(
			info.Links.Context,
			info.Links.Download,
		)

		creating[i] = attachment
	}

	for i, attachment := range updating {
		log.Info().Msgf("updating attachment: %q", attachment.Name)

		info, err := api.UpdateAttachment(
			page.ID,
			attachment.ID,
			attachment.Filename,
			AttachmentChecksumPrefix+attachment.Checksum,
			bytes.NewReader(attachment.FileBytes),
		)
		if err != nil {
			return nil, fmt.Errorf("unable to update attachment %q: %w", attachment.Name, err)
		}

		attachment.Link = path.Join(
			info.Links.Context,
			info.Links.Download,
		)

		updating[i] = attachment
	}

	for i := range existing {
		log.Info().Msgf("keeping unmodified attachment: %q", existing[i].Name)
	}

	attachments = []Attachment{}
	attachments = append(attachments, existing...)
	attachments = append(attachments, creating...)
	attachments = append(attachments, updating...)

	return attachments, nil
}

func ResolveLocalAttachments(opener vfs.Opener, base string, replacements []string) ([]Attachment, error) {
	attachments, err := prepareAttachments(opener, base, replacements)
	if err != nil {
		return nil, err
	}

	for i := range attachments {
		checksum, err := GetChecksum(bytes.NewReader(attachments[i].FileBytes))
		if err != nil {
			return nil, fmt.Errorf("unable to get checksum for attachment %q: %w", attachments[i].Name, err)
		}

		attachments[i].Checksum = checksum
	}
	return attachments, err
}

// prepareAttachements creates an array of attachement objects based on an array of filepaths
func prepareAttachments(opener vfs.Opener, base string, replacements []string) ([]Attachment, error) {
	attachments := []Attachment{}
	for _, name := range replacements {
		attachment, err := prepareAttachment(opener, base, name)
		if err != nil {
			return nil, err
		}

		attachments = append(attachments, attachment)
	}

	return attachments, nil
}

// prepareAttachement opens the file, reads its content and creates an attachement object
func prepareAttachment(opener vfs.Opener, base, name string) (Attachment, error) {
	attachmentPath := filepath.Join(base, name)
	file, err := opener.Open(attachmentPath)
	if err != nil {
		return Attachment{}, fmt.Errorf("unable to open file %q: %w", attachmentPath, err)
	}
	defer func() {
		_ = file.Close()
	}()

	fileBytes, err := io.ReadAll(file)
	if err != nil {
		return Attachment{}, fmt.Errorf("unable to read file %q: %w", attachmentPath, err)
	}

	attachment := Attachment{
		Name:      name,
		Filename:  strings.ReplaceAll(name, "/", "_"),
		FileBytes: fileBytes,
		Replace:   name,
	}

	// Try to detect image dimensions if it's an image attachment
	ext := strings.ToLower(filepath.Ext(name))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif":
		if config, _, err := image.DecodeConfig(bytes.NewReader(fileBytes)); err == nil {
			attachment.Width = strconv.Itoa(config.Width)
			attachment.Height = strconv.Itoa(config.Height)
		}
	}

	return attachment, nil
}

var riAttachmentTagRegexp = regexp.MustCompile(`(?is)<ri:attachment\b[^>]*\bri:filename\s*=\s*(?:"[^"]*"|'[^']*')[^>]*>`)

// replaceOutsideRIAttachmentTags replaces attachment references in Markdown
// while preserving typed Confluence attachment resource identifiers. The
// ri:filename attribute must remain a filename; replacing it with the remote
// download URL breaks macros whose parameter type is attachment.
func replaceOutsideRIAttachmentTags(markdown, from, to []byte) ([]byte, bool) {
	matches := riAttachmentTagRegexp.FindAllIndex(markdown, -1)
	if len(matches) == 0 {
		return bytes.ReplaceAll(markdown, from, to), bytes.Contains(markdown, from)
	}

	var output bytes.Buffer
	found := false
	start := 0
	for _, match := range matches {
		outside := markdown[start:match[0]]
		if bytes.Contains(outside, from) {
			found = true
		}
		output.Write(bytes.ReplaceAll(outside, from, to))

		protected := markdown[match[0]:match[1]]
		if bytes.Contains(protected, from) {
			found = true
		}
		output.Write(protected)
		start = match[1]
	}
	tail := markdown[start:]
	if bytes.Contains(tail, from) {
		found = true
	}
	output.Write(bytes.ReplaceAll(tail, from, to))
	return output.Bytes(), found
}

func CompileAttachmentLinks(markdown []byte, attachments []Attachment) []byte {
	links := map[string]string{}
	replaces := []string{}

	for _, attachment := range attachments {
		links[attachment.Replace] = parseAttachmentLink(attachment.Link)
		replaces = append(replaces, attachment.Replace)
	}

	// sort by length so first items will have bigger length
	// it's helpful for replacing in case of following names
	// attachments/a.jpg
	// attachments/a.jpg.jpg
	// so we replace longer and then shorter
	slices.SortStableFunc(replaces, func(a, b string) int {
		return cmp.Compare(len(b), len(a))
	})

	for _, replace := range replaces {
		to := links[replace]

		found := false
		legacy := "attachment://" + replace
		markdown, found = replaceOutsideRIAttachmentTags(markdown, []byte(legacy), []byte(to))
		if found {
			log.Debug().Msgf("replacing legacy link: %q -> %q", legacy, to)
		}

		var replaced bool
		markdown, replaced = replaceOutsideRIAttachmentTags(markdown, []byte(replace), []byte(to))
		if replaced {
			log.Debug().Msgf("replacing link: %q -> %q", replace, to)
			found = true
		}

		if !found {
			log.Warn().Msgf("unused attachment: %s", replace)
		}
	}

	return markdown
}

func GetChecksum(reader io.Reader) (string, error) {
	hash := sha256.New()
	if _, err := io.Copy(hash, reader); err != nil {
		return "", err
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

func parseAttachmentLink(attachLink string) string {
	uri, err := url.ParseRequestURI(attachLink)
	if err != nil {
		return strings.ReplaceAll(attachLink, "&", "&amp;")
	} else {
		return uri.Path +
			"?" + url.QueryEscape(uri.Query().Encode())
	}
}
