import type { ReactNode } from "react";
import {
  alpha,
  Box,
  Button,
  Paper,
  Stack,
  TextField,
  Typography,
} from "@mui/material";
import {
  CloudOutlined,
  FolderOutlined,
  LinkRounded,
} from "@mui/icons-material";
import { t as tr, useI18n } from "../lib/i18n";
import { radii } from "../theme";
import { HelpDetails } from "./Common";

import type { Direction } from "../lib/transferDraft";

export function directionTitle(value: Direction) {
  switch (value) {
    case "OSS_TO_OSS":
      return tr("对象存储 → 对象存储");
    case "LOCAL_TO_OSS":
      return tr("本地 → 对象存储");
    case "OSS_TO_LOCAL":
      return tr("对象存储 → 本地");
    case "URL_TO_OSS":
      return tr("URL 清单 → 对象存储");
  }
}

export function EndpointCard({
  source = false,
  direction,
  onChange,
  children,
}: {
  source?: boolean;
  direction: Direction;
  onChange: (value: Direction) => void;
  children: ReactNode;
}) {
  useI18n();
  const title = source ? tr("迁移源") : tr("迁移目标");
  const local = source
    ? direction === "LOCAL_TO_OSS"
    : direction === "OSS_TO_LOCAL";
  const url = source && direction === "URL_TO_OSS";
  const objectDirection = source
    ? direction === "OSS_TO_LOCAL"
      ? "OSS_TO_LOCAL"
      : "OSS_TO_OSS"
    : direction === "OSS_TO_LOCAL"
      ? "OSS_TO_OSS"
      : direction;
  const choices: {
    name: string;
    icon: ReactNode;
    selected: boolean;
    next: Direction;
    disabled?: boolean;
  }[] = [
    {
      name: tr("对象存储"),
      icon: <CloudOutlined />,
      selected: !url && !local,
      next: objectDirection,
    },
    {
      name: tr("本地目录"),
      icon: <FolderOutlined />,
      selected: local,
      next: source ? "LOCAL_TO_OSS" : "OSS_TO_LOCAL",
      disabled: !source && direction === "URL_TO_OSS",
    },
  ];
  if (source)
    choices.push({
      name: tr("URL 清单"),
      icon: <LinkRounded />,
      selected: url,
      next: "URL_TO_OSS",
    });
  return (
    <Paper variant="outlined" sx={{ p: { xs: 2, md: 3 }, minWidth: 0 }}>
      <Typography variant="h6" sx={{ mb: 2 }}>
        {title}
      </Typography>
      <EndpointChoices
        title={title}
        choices={choices.map((choice) => ({
          ...choice,
          ariaLabel:
            (choice.next === "OSS_TO_OSS" && source && choice.selected) ||
            (choice.selected && choice.next !== "OSS_TO_OSS" && !local && !url)
              ? choice.name
              : choice.name + " · " + directionTitle(choice.next),
        }))}
        onChange={onChange}
      />
      <Stack spacing={2.25}>{children}</Stack>
    </Paper>
  );
}

export function EndpointChoices<T extends string>({
  title,
  choices,
  onChange,
}: {
  title: string;
  choices: {
    name: string;
    icon: ReactNode;
    next: T;
    selected: boolean;
    disabled?: boolean;
    ariaLabel?: string;
  }[];
  onChange: (value: T) => void;
}) {
  const { locale } = useI18n();
  return (
    <Box
      role="group"
      aria-label={title}
      sx={{
        display: "grid",
        containerType: "inline-size",
        gridTemplateColumns:
          locale !== "zh-CN" &&
          choices.length === 3 &&
          choices[0].name === tr("对象存储")
            ? locale === "ja-JP"
              ? "minmax(0,1.9fr) minmax(0,1fr) minmax(0,1fr)"
              : "minmax(0,1.35fr) minmax(0,1fr) minmax(0,1fr)"
            : "repeat(" + choices.length + ",minmax(0,1fr))",
        gap: 0.5,
        p: 0.5,
        borderRadius: radii.control,
        bgcolor: (theme) => alpha(theme.palette.primary.main, 0.055),
        mb: 2.5,
      }}
    >
      {choices.map(({ name, icon, next, selected, disabled, ariaLabel }) => (
        <Button
          key={name}
          aria-pressed={selected}
          aria-label={ariaLabel || name}
          disabled={disabled}
          onClick={() => {
            if (!selected) onChange(next);
          }}
          sx={{
            textTransform: "none",
            color: selected ? "primary.main" : "text.primary",
            minWidth: 0,
            px: { xs: 0.4, sm: 1 },
            py: 1,
            wordBreak: "normal",
            whiteSpace: "normal",
            overflowWrap: "anywhere",
            "@container (max-width: 440px)": {
              px: 0.4,
              fontSize: 12,
              "& svg": { display: "none" },
            },
            gap: 0.85,
            lineHeight: 1.25,
            borderRadius: "12px",
            fontWeight: selected ? 650 : 450,
            fontSize: { xs: 12, sm: 14 },
            bgcolor: (theme) =>
              selected
                ? alpha(
                    theme.palette.primary.main,
                    theme.palette.mode === "dark" ? 0.22 : 0.13,
                  )
                : "transparent",
            "&:hover": {
              bgcolor: (theme) =>
                alpha(theme.palette.primary.main, selected ? 0.18 : 0.07),
            },
            "& svg": {
              fontSize: 20,
              display: { xs: "none", sm: "block" },
              color: selected ? "primary.main" : "text.secondary",
            },
          }}
        >
          {icon}
          <Box component="span" sx={{ minWidth: 0, textWrap: "balance" }}>
            {name}
          </Box>
        </Button>
      ))}
    </Box>
  );
}

export function URLFields({
  comparison = false,
  value,
  onChange,
}: {
  comparison?: boolean;
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <>
      <TextField
        fullWidth
        required
        multiline
        minRows={4}
        maxRows={12}
        label={comparison ? tr("URL 和对应 Key") : tr("URL 和目标 Key")}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        placeholder={
          "https://example.org/01.jpg\tphotos/01.jpg\nhttps://example.org/02.jpg\tphotos/02.jpg"
        }
        slotProps={{
          inputLabel: { shrink: true },
          htmlInput: { spellCheck: false, autoCapitalize: "off" },
        }}
        sx={{
          "& textarea": {
            fontFamily: "var(--font-mono)",
            fontSize: 13,
            lineHeight: 1.8,
            tabSize: 4,
          },
        }}
      />
      <HelpDetails summary={tr("清单格式")}>
        {tr(
          "每行一个公开 HTTP(S) 地址和目标 Key，用制表符分隔。最多 128 行、64 KiB。仅支持默认端口，源站须支持 HEAD 和 GET。",
        )}
      </HelpDetails>
      <Typography variant="caption" color="warning.main">
        {comparison
          ? tr("仅限公开地址，请勿填写凭据或签名链接。")
          : tr("地址将随任务保存。请勿填写凭据或签名链接。")}
      </Typography>
    </>
  );
}
