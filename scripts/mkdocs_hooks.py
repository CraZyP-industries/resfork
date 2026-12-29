from pathlib import Path
from mkdocs.structure.files import File

ROOT = Path(__file__).resolve().parent.parent


def on_files(files, config):
    content = (ROOT / "CHANGELOG.md").read_text(encoding="utf-8")
    content = content.replace(
        "](docs/MOBILE_APPS.md)",
        "](https://github.com/CraZyP-industries/resfork/blob/main/docs/MOBILE_APPS.md)",
    )
    files.append(File.generated(config, "changelog.md", content=content))
    return files
