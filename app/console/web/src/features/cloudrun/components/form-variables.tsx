import { useState } from "react"
import { FileInput, KeyRound, Plus } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"
import { parseDotEnv, type EnvDraft } from "../form-model"
import { FormField, FormSelect, RemoveButton } from "./form-fields"

export function FormVariables({ env, errors, onChange, text, onTextChange }: {
  env: EnvDraft[]
  errors: Record<string, string>
  onChange: (env: EnvDraft[]) => void
  text: string
  onTextChange: (text: string) => void
}) {
  const [importErrors, setImportErrors] = useState<string[]>([])

  function importVariables() {
    const result = parseDotEnv(text, env)
    setImportErrors(result.errors)
    if (result.errors.length) return
    onChange([...env, ...result.rows])
    onTextChange("")
  }

  return (
    <div id="env" tabIndex={-1} className="space-y-4">
      {env.map((row, index) => {
        const id = `env-${index}`
        const { name } = row
        const update = (next: EnvDraft) => onChange(env.with(index, next))
        return (
          <div key={index} className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] gap-2 sm:grid-cols-[minmax(0,1fr)_7rem_minmax(0,1fr)_auto]">
            <FormField id={`${id}-name`} label="变量名" value={name} error={errors[`${id}-name`]}
              className="font-mono" autoCapitalize="none" spellCheck={false}
              onChange={(name) => update({ ...row, name })} />
            <FormSelect id={`${id}-type`} label="类型" value={"value" in row ? "plain" : "secret"}
              options={[{ value: "plain", label: "普通变量" }, { value: "secret", label: "受管密钥" }]}
              onChange={(type) => update(type === "plain" ? { name, value: "" } : { name, secretValue: "" })} />
            {"originalName" in row ? (
              <div className="flex min-h-8 flex-wrap items-center gap-2 sm:pt-5">
                <span className="text-[13px] text-muted-foreground">保留原值</span>
                <Button type="button" size="sm" variant="outline" onClick={() => update({ name, secretValue: "" })}>
                  <KeyRound />替换密钥
                </Button>
              </div>
            ) : "secretValue" in row ? (
              <FormField id={`${id}-value`} label="新密钥值" type="password" autoComplete="new-password"
                value={row.secretValue} error={errors[`${id}-value`]}
                onChange={(secretValue) => update({ name, secretValue })} />
            ) : (
              <FormField id={`${id}-value`} label="变量值" value={row.value} spellCheck={false}
                onChange={(value) => update({ name, value })} />
            )}
            <div className="pt-5">
              <RemoveButton label={`移除变量 ${index + 1}`} onClick={() => onChange(env.toSpliced(index, 1))} />
            </div>
          </div>
        )
      })}
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant="outline" onClick={() => onChange([...env, { name: "", value: "" }])}>
          <Plus />添加变量
        </Button>
        <Button type="button" variant="outline" onClick={() => onChange([...env, { name: "", secretValue: "" }])}>
          <KeyRound />添加密钥
        </Button>
      </div>
      <div className="space-y-2 border-t pt-4">
        <Label htmlFor="env-import">从 .env 导入普通变量</Label>
        <Textarea id="env-import" className="max-h-48 font-mono" value={text} spellCheck={false}
          placeholder={"APP_ENV=production\nLOG_LEVEL=info"} autoComplete="off"
          aria-invalid={!!errors["env-import"] || importErrors.length > 0} aria-describedby="env-import-errors"
          onChange={(event) => {
            setImportErrors([])
            onTextChange(event.target.value)
          }} />
        <div id="env-import-errors" role="alert" className="text-[13px] text-status-danger">
          {importErrors.length ? importErrors.map((error) => <p key={error}>{error}</p>) : errors["env-import"]}
        </div>
        <Button type="button" variant="outline" disabled={!text.trim()} onClick={importVariables}>
          <FileInput />导入变量
        </Button>
      </div>
    </div>
  )
}
