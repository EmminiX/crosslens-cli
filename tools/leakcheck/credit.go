package main

import "strings"

// Keep the public credit visible for review. Only this exact declaration and
// the exact lines at the listed locations may carry it. Scope and dependency
// names use the same brand. New wording, packages or versions need review.
const publicBrand = "MayArt Labs"

var publicScope = "@" + strings.ReplaceAll(strings.ToLower(publicBrand), " ", "-")

// Every released version stays here: the public history keeps the manifests of each of them.
// The last one is the version being released, the only one an archive may carry in its name.
var releasedVersions = []string{"0.1.0", "0.1.1"}
var installLine = "npm install -g " + publicScope + "/crosslens && crosslens version"
var releasedTargets = []string{"darwin-arm64", "darwin-x64", "linux-arm64", "linux-x64", "win32-x64"}

// installLineAllowed names the only homes of the install command: the two source files, the readme
// in the launcher's own tarball and the readme in the five release archives. No other shipped file
// may carry it, a platform tarball included.
func installLineAllowed(file, outer string, archive bool) bool {
	version := releasedVersions[len(releasedVersions)-1]
	switch file {
	case "npm/crosslens/README.md":
		return !archive
	case "package/README.md":
		return archive && outer == "npm/"+publicScope[1:]+"-crosslens-"+version+".tgz"
	case "README.md":
		for _, target := range releasedTargets {
			extension := ".tar.gz"
			if target == "win32-x64" {
				extension = ".zip"
			}
			if outer == "crosslens-"+version+"-"+target+extension {
				return archive
			}
		}
		return !archive
	}
	return false
}

func approvedCredit(file, outer, line string, archive bool) string {
	if line == installLine && installLineAllowed(file, outer, archive) {
		return publicScope
	}
	switch file {
	case "tools/leakcheck/credit.go":
		if !archive && line == "const publicBrand = \""+publicBrand+"\"" {
			return publicBrand
		}
	case "NOTICE", "package/NOTICE":
		if (file == "NOTICE" || archive) && line == "A "+publicBrand+" product." {
			return publicBrand
		}
	case "README.md":
		if line == "crosslens is a local source-repository audit tool from "+publicBrand+"." {
			return publicBrand
		}
	case "GOVERNANCE.md":
		if !archive && line == "The "+publicBrand+" project steward is the release maintainer and has final" {
			return publicBrand
		}
	default:
		packed := archive && file == "package/package.json"
		launcher := !archive && file == "npm/crosslens/package.json"
		if !packed && !launcher && (archive || !strings.HasPrefix(file, "npm/platforms/")) {
			return ""
		}
		pkg := publicScope + "/crosslens"
		if (packed || launcher) && line == "  \"name\": \""+pkg+"\"," {
			return publicScope
		}
		manifest := packed || launcher
		for _, target := range releasedTargets {
			platform := file == "npm/platforms/"+target+"/package.json"
			manifest = manifest || platform
			name := pkg + "-" + target
			if (packed || platform) && line == "  \"name\": \""+name+"\"," {
				return publicScope
			}
			for _, version := range releasedVersions {
				dep := "    \"" + name + "\": \"" + version + "\""
				if target != "win32-x64" {
					dep += ","
				}
				if (packed || launcher) && line == dep {
					return publicScope
				}
			}
		}
		if manifest && line == "  \"author\": \""+publicBrand+"\"," {
			return publicBrand
		}
	}
	return ""
}

// Only the colliding brand entries see masked credits. Every other entry and
// every generic check sees the entire original item, including adjacent text.
func (s *Scanner) scanReleaseText(file, text string, o scanOpts) []Hit {
	if o.strict || o.raw || o.binaryMember || o.exec || o.container ||
		(!strings.Contains(text, publicBrand) && !strings.Contains(text, publicScope)) {
		return s.ScanText(file, text, o)
	}
	lines := strings.Split(text, "\n")
	changed := false
	for i, line := range lines {
		if approved := approvedCredit(file, o.outer, line, o.archive); approved != "" {
			lines[i] = strings.Replace(line, approved, "", 1)
			changed = true
		}
	}
	if !changed {
		return s.ScanText(file, text, o)
	}
	return s.scanMaskedCredit(file, text, strings.Join(lines, "\n"), o)
}

// Each piece of tar padding carries its outer file's label. The six exact
// npm labels are public. Their contents and member names remain unmodified.
func (s *Scanner) scanReleaseName(name string, o scanOpts) []Hit {
	if o.archive && o.container && o.raw {
		stem := "npm/" + publicScope[1:] + "-crosslens"
		suffix := "-" + releasedVersions[len(releasedVersions)-1] + ".tgz"
		if name == stem+suffix {
			return s.scanMaskedCredit(name, name, "npm/-crosslens"+suffix, o)
		}
		for _, target := range releasedTargets {
			if name == stem+"-"+target+suffix {
				return s.scanMaskedCredit(name, name, "npm/-crosslens-"+target+suffix, o)
			}
		}
	}
	return s.ScanText(name, name, o)
}

func (s *Scanner) scanMaskedCredit(file, text, masked string, o scanOpts) []Hit {
	ordinary, brand := *s, Scanner{}
	ordinary.deny = nil
	full := fold(publicBrand)
	for _, e := range s.deny {
		switch e.text {
		case strings.Fields(full)[0], full, squash(full), publicScope[1:]:
			if !e.word {
				brand.deny = append(brand.deny, e)
				continue
			}
		}
		ordinary.deny = append(ordinary.deny, e)
	}
	hits := ordinary.ScanText(file, text, o)
	for _, hit := range brand.ScanText(file, masked, o) {
		if hit.Class == "denylist" {
			hits = append(hits, hit)
		}
	}
	return hits
}
