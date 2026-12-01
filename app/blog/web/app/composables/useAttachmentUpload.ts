import type { Attachment } from '@plateau/api/plateau/blog/attachment/v1'
import { formatAttachmentSnippet } from '~/utils/markdown'

export function useAttachmentUpload() {
  const api = useBlogApi()
  const uploading = ref(false)
  const uploadProgressText = ref('')

  async function uploadFile(file: File): Promise<Attachment> {
    const ticket = await api.attachment.CreateUploadTicket({
      filename: file.name || 'upload.bin',
      mimeType: file.type || 'application/octet-stream',
      sizeBytes: String(file.size || 0),
    })

    const uploadUrl = ticket.uploadUrl
    const attachmentName = ticket.attachment?.name
    if (!uploadUrl || !attachmentName) {
      throw new Error('上传凭证不完整，请重试。')
    }

    const headers = new Headers(ticket.uploadHeaders || {})
    if (!headers.has('Content-Type')) {
      headers.set('Content-Type', file.type || 'application/octet-stream')
    }

    const putResp = await fetch(uploadUrl, {
      method: 'PUT',
      headers,
      body: file,
    })
    if (!putResp.ok) {
      throw new Error(`对象存储上传失败（HTTP ${putResp.status}）`)
    }

    return await api.attachment.CompleteAttachmentUpload({
      name: attachmentName,
    })
  }

  async function uploadFiles(rawFiles: FileList | File[]): Promise<Attachment[]> {
    const files = Array.from(rawFiles)
    if (!files.length) return []
    uploading.value = true
    const results: Attachment[] = []
    try {
      for (let idx = 0; idx < files.length; idx++) {
        const current = files[idx]!
        uploadProgressText.value = `正在上传 (${idx + 1}/${files.length})：${current.name}`
        results.push(await uploadFile(current))
      }
      return results
    } finally {
      uploading.value = false
      uploadProgressText.value = ''
    }
  }

  return {
    uploading,
    uploadProgressText,
    uploadFile,
    uploadFiles,
    formatAttachmentSnippet,
  }
}
