import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { changeLang, type Lang } from "@/lib/i18n";
import { cn } from "@/lib/utils";

const LANG_OPTIONS: Array<{ lang: Lang; label: string }> = [
  { lang: "zh", label: "中" },
  { lang: "en", label: "EN" },
];

/**
 * 中/英切换按钮（ADR-0009）：点击即切换语言并持久化偏好（localStorage），
 * 当前语言高亮；语言名各按自身书写（「中」/「EN」），不参与翻译。
 */
export function LangToggle({ className }: { className?: string }) {
  const { i18n, t } = useTranslation();
  const current = i18n.language.startsWith("en") ? "en" : "zh";

  return (
    <div
      className={cn("inline-flex items-center rounded-md border p-0.5", className)}
      role="group"
      aria-label={t("common.language")}
    >
      {LANG_OPTIONS.map((opt) => (
        <Button
          key={opt.lang}
          variant="ghost"
          size="sm"
          className={cn(
            "h-6 px-2 text-xs font-medium",
            current === opt.lang
              ? "bg-accent font-semibold text-primary"
              : "text-muted-foreground",
          )}
          aria-pressed={current === opt.lang}
          onClick={() => changeLang(opt.lang)}
        >
          {opt.label}
        </Button>
      ))}
    </div>
  );
}
