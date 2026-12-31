// POST /api/stages/{id}/dialog/answer: опция или свободный текст.
export type DialogAnswer = {
  questionId: string
  value: string
}
