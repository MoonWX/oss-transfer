import {
  Box,
  Button,
  IconButton,
  InputAdornment,
  MenuItem,
  Paper,
  Stack,
  TextField,
  Tooltip,
  Typography,
} from "@mui/material";
import {
  AddRounded,
  FilterAltOutlined,
  InfoOutlined,
  RemoveCircleOutlineRounded,
} from "@mui/icons-material";
import { t as tr, useI18n } from "../lib/i18n";
import { useServerInfo } from "../lib/serverInfo";
import {
  filterZone,
  ruleAction,
  ruleType,
  type Criterion,
  type ObjectRule,
} from "../lib/transferCriteria";
import SelectField from "./SelectField";

export function TransferCriteria({
  rows,
  onChange,
}: {
  rows: Criterion[];
  onChange: (next: Criterion[]) => void;
}) {
  const { locale } = useI18n();
  const serverZone = useServerInfo().timeZone;
  const actionLabel = [tr("包含"), tr("排除"), tr("修改时间")];
  const dateCount = rows.filter((row) => row.action === "TIME").length;
  const pathsFull = rows.length - dateCount >= 100;
  const nextTime = rows.some((row) => row.type === "AFTER")
    ? "BEFORE"
    : "AFTER";
  const add = () => {
    const next: Criterion = pathsFull
      ? { action: "TIME", type: nextTime, pattern: "" }
      : {
          action: rows.some((row) => row.action === "INCLUDE")
            ? "EXCLUDE"
            : "INCLUDE",
          type: "GLOB",
          pattern: "",
        };
    onChange([...rows, next]);
  };
  return (
    <Paper
      variant="outlined"
      sx={{ px: { xs: 2, md: 3 }, py: 2.25, minWidth: 0 }}
      data-testid="object-criteria"
    >
      <Stack
        direction="row"
        alignItems="center"
        gap={0.75}
        justifyContent="space-between"
      >
        <Stack
          direction="row"
          alignItems="center"
          gap={0.5}
          sx={{ minWidth: 0 }}
        >
          <FilterAltOutlined
            color="primary"
            fontSize="small"
            sx={{ display: { xs: "none", sm: "inline-block" } }}
          />
          <Typography
            variant="subtitle1"
            fontWeight={600}
            sx={{ lineHeight: 1.35 }}
          >
            {locale === "ja-JP" ? tr("筛选条件") : tr("对象筛选")}
          </Typography>
          <Tooltip
            arrow
            title={tr(
              "相对源前缀匹配。包含条件满足任一条即可，命中排除条件则跳过。修改时间须同时满足。",
            )}
          >
            <IconButton
              aria-label={tr("排除优先")}
              size="small"
              sx={{ color: "text.secondary" }}
            >
              <InfoOutlined sx={{ fontSize: 17 }} />
            </IconButton>
          </Tooltip>
        </Stack>
        <Button
          size="small"
          startIcon={<AddRounded />}
          sx={{ flexShrink: 0, px: 0.75 }}
          onClick={add}
          disabled={pathsFull && dateCount >= 2}
        >
          {tr("添加条件")}
        </Button>
      </Stack>
      {rows.map((row, i) => {
        const update = (next: Criterion) =>
          onChange(rows.map((r, index) => (index === i ? next : r)));
        const changeAction = (action: Criterion["action"]) => {
          if (row.action === action) return;
          if (action === "TIME")
            update({ action, type: nextTime, pattern: "" });
          else if (row.action === "TIME")
            update({ action, type: "GLOB", pattern: "" });
          else update({ ...row, action });
        };
        const changeType = (value: string) => {
          if (row.action === "TIME")
            update({ ...row, type: value === "AFTER" ? "AFTER" : "BEFORE" });
          else update({ ...row, type: value as ObjectRule["type"] });
        };
        const time = row.action === "TIME";
        const zone = filterZone(row) || serverZone;
        const offset = time
          ? row.timestamp?.match(/(?:Z|[+-]\d\d:\d\d)$/)?.[0]
          : "";
        return (
          <Box
            key={i}
            data-testid="criterion"
            sx={{
              display: "grid",
              gap: { xs: 1, md: 1.5 },
              mt: 1.5,
              alignItems: "center",
              gridTemplateColumns: {
                xs: "minmax(0,1fr) minmax(0,1fr) auto",
                md: "minmax(118px,1fr) minmax(145px,1fr) minmax(285px,2.1fr) auto",
              },
              "& > *": { minWidth: 0 },
            }}
          >
            <SelectField
              size="small"
              fullWidth
              value={row.action}
              onChange={(e) =>
                changeAction(e.target.value as Criterion["action"])
              }
              slotProps={{
                select: {
                  SelectDisplayProps: {
                    "aria-label": tr("条件 {n} · 范围", { n: i + 1 }),
                  },
                },
              }}
            >
              <MenuItem value="INCLUDE" disabled={time && pathsFull}>
                {actionLabel[0]}
              </MenuItem>
              <MenuItem value="EXCLUDE" disabled={time && pathsFull}>
                {actionLabel[1]}
              </MenuItem>
              <MenuItem value="TIME" disabled={!time && dateCount >= 2}>
                {actionLabel[2]}
              </MenuItem>
            </SelectField>
            <SelectField
              size="small"
              fullWidth
              value={row.type}
              onChange={(e) => changeType(e.target.value)}
              slotProps={{
                select: {
                  SelectDisplayProps: {
                    "aria-label": tr("条件 {n} · 匹配方式", { n: i + 1 }),
                  },
                },
              }}
            >
              {(time
                ? (["AFTER", "BEFORE"] as const)
                : (["GLOB", "REGEX", "PREFIX"] as const)
              ).map((type) => (
                <MenuItem
                  key={type}
                  value={type}
                  disabled={time && dateCount === 2 && row.type !== type}
                >
                  {ruleType(type)}
                </MenuItem>
              ))}
            </SelectField>
            <TextField
              fullWidth
              size="small"
              type={time ? "datetime-local" : "text"}
              placeholder={
                time
                  ? undefined
                  : row.type === "GLOB"
                    ? "**/*.jpg"
                    : row.type === "REGEX"
                      ? "(^|/)tmp/"
                      : "photos/"
              }
              value={row.pattern}
              sx={{
                gridColumn: { xs: "1 / -1", md: "auto" },
                "& input": {
                  fontFamily: "var(--font-mono)",
                  fontSize: 14,
                  minWidth: 0,
                },
              }}
              onChange={(event) => {
                const pattern = event.target.value;
                if (row.action === "TIME") {
                  const full =
                    pattern.length === 16 ? pattern + ":00" : pattern;
                  update({
                    ...row,
                    pattern,
                    timestamp: offset && pattern ? full + offset : undefined,
                  });
                } else update({ ...row, pattern });
              }}
              slotProps={{
                htmlInput: {
                  step: time ? 1 : undefined,
                  spellCheck: false,
                  "aria-label": time
                    ? row.type === "AFTER"
                      ? tr("修改时间不早于")
                      : tr("修改时间早于")
                    : tr("条件 {n} · 匹配内容", { n: i + 1 }),
                },
                input: {
                  endAdornment:
                    time && zone ? (
                      <InputAdornment position="end">
                        <Tooltip
                          title={tr("时间按服务端时区（{zone}）解释。", {
                            zone,
                          })}
                          disableHoverListener={Boolean(offset)}
                          disableTouchListener={Boolean(offset)}
                        >
                          <Typography
                            variant="caption"
                            noWrap
                            sx={{ maxWidth: { xs: 80, lg: 145 } }}
                          >
                            {zone}
                          </Typography>
                        </Tooltip>
                      </InputAdornment>
                    ) : undefined,
                },
              }}
            />
            <IconButton
              size="small"
              aria-label={tr("移除条件 {n}", { n: i + 1 })}
              sx={{ gridColumn: { xs: 3, md: 4 }, gridRow: 1 }}
              onClick={() => onChange(rows.filter((_, index) => index !== i))}
            >
              <RemoveCircleOutlineRounded fontSize="small" />
            </IconButton>
          </Box>
        );
      })}
    </Paper>
  );
}

export function RuleSummary({ rules }: { rules: ObjectRule[] }) {
  return (
    <Stack gap={1}>
      {rules.map((row, index) => (
        <Box
          key={index}
          sx={{
            display: "grid",
            gap: 1,
            gridTemplateColumns: "auto auto minmax(0,1fr)",
            typography: "body2",
          }}
        >
          <Typography variant="body2">{ruleAction(row)}</Typography>
          <Typography variant="body2" color="text.secondary">
            {ruleType(row.type)}
          </Typography>
          <Box
            component="code"
            sx={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}
          >
            {row.pattern}
          </Box>
        </Box>
      ))}
    </Stack>
  );
}
