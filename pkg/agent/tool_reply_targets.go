package agent

import (
	"path/filepath"
	"slices"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// toolReplyAccess only describes interference within one answer. A target
// key never grants access and isn't used as a path by a worker.
type toolReplyAccess struct {
	keys          []string
	pictureFolder string
	change        bool
	search        bool
}

func (b *toolReply) independentAccess(index int, name string, body *tools.PreparedToolExecution) (toolReplyAccess, bool) {
	keys, known := body.FileTargetsForOrdering()
	if !known {
		return toolReplyAccess{}, false
	}
	folder, known := body.PictureFolderForOrdering()
	if !known {
		return toolReplyAccess{}, false
	}
	next := toolReplyAccess{keys: keys, pictureFolder: folder}
	switch name {
	case "write_file", "edit_file", "append_file", "knowledge_edit", "remember", "create_image":
		next.change = true
	case "grep", "list_directory", "library_list", "knowledge_find", "knowledge_list", "recall_memory", "get_usage":
		next.search = true
	}
	for i := b.firstPending; i < index; i++ {
		slot := &b.slots[i]
		if slot.frame != nil && next.conflicts(slot.access) {
			return toolReplyAccess{}, false
		}
	}
	return next, true
}

func (a toolReplyAccess) conflicts(earlier toolReplyAccess) bool {
	if (a.change && earlier.search) || (a.search && earlier.change) {
		return true
	}
	// Another body may read or change a file whose name the earlier image
	// settlement has yet to select. Picture writes themselves stay ordered
	// at settlement, so sharing just the output folder is not a conflict.
	if a.touchesPictureFolder(earlier.pictureFolder) || earlier.touchesPictureFolder(a.pictureFolder) {
		return true
	}
	for _, key := range a.keys {
		if slices.Contains(earlier.keys, key) {
			return true
		}
	}
	return false
}

func (a toolReplyAccess) touchesPictureFolder(folder string) bool {
	return folder != "" && slices.ContainsFunc(a.keys, func(key string) bool {
		return key == folder || filepath.Dir(key) == folder
	})
}
