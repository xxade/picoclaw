import { useTranslation } from "react-i18next"

import type { ChannelConfig } from "@/api/channels"
import {
  type ArrayFieldFlusher,
  ChannelArrayListField,
} from "@/components/channels/channel-array-list-field"
import {
  asStringArray,
  parseAllowFromInput,
} from "@/components/channels/channel-array-utils"
import { getSecretInputPlaceholder } from "@/components/channels/channel-config-fields"
import { Field, KeyInput, SwitchCardField } from "@/components/shared-form"
import { Card, CardContent } from "@/components/ui/card"
import { Input } from "@/components/ui/input"

import { StreamingConfigField } from "./streaming-config-field"

interface TelegramFormProps {
  config: ChannelConfig
  onChange: (key: string, value: unknown) => void
  configuredSecrets: string[]
  fieldErrors?: Record<string, string>
  registerArrayFieldFlusher?: (
    fieldPath: string,
    flusher: ArrayFieldFlusher | null,
  ) => void
  arrayFieldResetVersion?: number
}

function asString(value: unknown): string {
  return typeof value === "string" ? value : ""
}

function asRecord(value: unknown): Record<string, unknown> {
  if (value && typeof value === "object" && !Array.isArray(value)) {
    return value as Record<string, unknown>
  }
  return {}
}

function asBool(value: unknown): boolean {
  return value === true
}

export function TelegramForm({
  config,
  onChange,
  configuredSecrets,
  fieldErrors = {},
  registerArrayFieldFlusher,
  arrayFieldResetVersion,
}: TelegramFormProps) {
  const { t } = useTranslation()
  const typingConfig = asRecord(config.typing)
  const placeholderConfig = asRecord(config.placeholder)
  const placeholderEnabled = asBool(placeholderConfig.enabled)
  const workingEmojiConfig = asRecord(config.working_emoji)

  return (
    <div className="space-y-6">
      <Card className="shadow-sm">
        <CardContent className="divide-border/60 divide-y px-6 py-0 [&>div]:py-5">
          <Field
            label={t("channels.field.token")}
            required
            hint={t("channels.form.desc.token")}
            error={fieldErrors.token}
          >
            <KeyInput
              value={asString(config._token)}
              onChange={(v) => onChange("_token", v)}
              placeholder={getSecretInputPlaceholder(
                configuredSecrets,
                "token",
                t("channels.field.secretHintSet"),
                t("channels.field.tokenPlaceholder"),
              )}
            />
          </Field>

          <Field
            label={t("channels.field.baseUrl")}
            hint={t("channels.form.desc.baseUrl")}
          >
            <Input
              value={asString(config.base_url)}
              onChange={(e) => onChange("base_url", e.target.value)}
              placeholder="https://api.telegram.org"
            />
          </Field>

          <div>
            <SwitchCardField
              label={t("channels.field.richFormat")}
              hint={t("channels.form.desc.richFormat")}
              checked={config.rich_format !== false}
              onCheckedChange={(checked) =>
                onChange("rich_format", checked)
              }
              ariaLabel={t("channels.field.richFormat")}
            />
          </div>

          <div>
            <SwitchCardField
              label={t("channels.field.useMarkdownV2")}
              hint={t("channels.form.desc.useMarkdownV2")}
              checked={asBool(config.use_markdown_v2)}
              onCheckedChange={(checked) =>
                onChange("use_markdown_v2", checked)
              }
              ariaLabel={t("channels.field.useMarkdownV2")}
            />
          </div>

          <Field
            label={t("channels.field.tableMode")}
            hint={t("channels.form.desc.tableMode")}
          >
            <Input
              value={asString(config.table_mode)}
              onChange={(e) => onChange("table_mode", e.target.value)}
              placeholder="auto"
            />
          </Field>

          <Field
            label={t("channels.field.tableMaxWidth")}
            hint={t("channels.form.desc.tableMaxWidth")}
          >
            <Input
              value={
                config.table_max_width != null
                  ? String(config.table_max_width)
                  : ""
              }
              onChange={(e) =>
                onChange(
                  "table_max_width",
                  e.target.value === "" ? 0 : Number(e.target.value) || 0,
                )
              }
              placeholder="60"
              inputMode="numeric"
            />
          </Field>

          <Field
            label={t("channels.field.mediaGroupDelayMs")}
            hint={t("channels.form.desc.mediaGroupDelayMs")}
          >
            <Input
              value={
                config.media_group_delay_ms != null
                  ? String(config.media_group_delay_ms)
                  : ""
              }
              onChange={(e) =>
                onChange(
                  "media_group_delay_ms",
                  e.target.value === "" ? 0 : Number(e.target.value) || 0,
                )
              }
              placeholder="500"
              inputMode="numeric"
            />
          </Field>

          <Field
            label={t("channels.field.workingEmojiSet")}
            hint={t("channels.form.desc.workingEmojiSet")}
          >
            <Input
              value={asString(workingEmojiConfig.set)}
              onChange={(e) =>
                onChange("working_emoji", {
                  ...workingEmojiConfig,
                  set: e.target.value,
                })
              }
              placeholder="blackwhiteqq_by_emsetbot"
            />
          </Field>

          <ChannelArrayListField
            label={t("channels.field.workingEmojiIds")}
            hint={t("channels.form.desc.workingEmojiIds")}
            value={asStringArray(workingEmojiConfig.ids)}
            onChange={(value) =>
              onChange("working_emoji", { ...workingEmojiConfig, ids: value })
            }
            placeholder={t("channels.field.workingEmojiIdsPlaceholder")}
            fieldPath="working_emoji.ids"
            registerFlusher={registerArrayFieldFlusher}
            resetVersion={arrayFieldResetVersion}
          />
        </CardContent>
      </Card>

      <Card className="shadow-sm">
        <CardContent className="divide-border/60 divide-y px-6 py-0 [&>div]:py-5">
          <Field
            label={t("channels.field.proxy")}
            hint={t("channels.form.desc.proxy")}
          >
            <Input
              value={asString(config.proxy)}
              onChange={(e) => onChange("proxy", e.target.value)}
              placeholder="http://127.0.0.1:7890"
            />
          </Field>
          <ChannelArrayListField
            label={t("channels.field.allowFrom")}
            hint={t("channels.form.desc.allowFrom")}
            value={asStringArray(config.allow_from)}
            onChange={(value) => onChange("allow_from", value)}
            placeholder={t("channels.field.allowFromPlaceholder")}
            parser={parseAllowFromInput}
            fieldPath="allow_from"
            registerFlusher={registerArrayFieldFlusher}
            resetVersion={arrayFieldResetVersion}
          />

          <ChannelArrayListField
            label={t("channels.field.allowChats")}
            hint={t("channels.form.desc.allowChats")}
            value={asStringArray(config.allow_chats)}
            onChange={(value) => onChange("allow_chats", value)}
            placeholder={t("channels.field.allowChatsPlaceholder")}
            parser={parseAllowFromInput}
            fieldPath="allow_chats"
            registerFlusher={registerArrayFieldFlusher}
            resetVersion={arrayFieldResetVersion}
          />

          <div>
            <SwitchCardField
              label={t("channels.field.typingEnabled")}
              hint={t("channels.form.desc.typingEnabled")}
              checked={asBool(typingConfig.enabled)}
              onCheckedChange={(checked) =>
                onChange("typing", { ...typingConfig, enabled: checked })
              }
              ariaLabel={t("channels.field.typingEnabled")}
            />
          </div>

          <div>
            <StreamingConfigField
              value={config.streaming}
              onChange={(value) => onChange("streaming", value)}
            />
          </div>

          <div>
            <SwitchCardField
              label={t("channels.field.placeholderEnabled")}
              hint={t("channels.form.desc.placeholderEnabled")}
              checked={placeholderEnabled}
              onCheckedChange={(checked) =>
                onChange("placeholder", {
                  ...placeholderConfig,
                  enabled: checked,
                })
              }
              ariaLabel={t("channels.field.placeholderEnabled")}
            >
              {placeholderEnabled && (
                <div className="space-y-1">
                  <Input
                    value={asString(placeholderConfig.text)}
                    onChange={(e) =>
                      onChange("placeholder", {
                        ...placeholderConfig,
                        text: e.target.value,
                      })
                    }
                    placeholder={t("channels.field.placeholderText")}
                    aria-label={t("channels.field.placeholderText")}
                  />
                </div>
              )}
            </SwitchCardField>
          </div>
        </CardContent>
      </Card>
    </div>
  )
}
