package documentapi_test

import (
	"testing"

	"mural-uni.local/college-api-go/internal/adapter/rest/handler/documentapi"
)

// Expected values were produced by spring-web 6.1.8 (the version the Java API
// ran): ContentDisposition.attachment().filename(name, UTF_8).build().toString().
func TestContentDispositionMatchesSpring(t *testing.T) {
	tests := map[string]string{
		"report.pdf":            `attachment; filename="=?UTF-8?Q?report.pdf?="; filename*=UTF-8''report.pdf`,
		"relatório final.pdf":   `attachment; filename="=?UTF-8?Q?relat=C3=B3rio_final.pdf?="; filename*=UTF-8''relat%C3%B3rio%20final.pdf`,
		"a b_c=d?e.txt":         `attachment; filename="=?UTF-8?Q?a_b=5Fc=3Dd=3Fe.txt?="; filename*=UTF-8''a%20b_c%3Dd%3Fe.txt`,
		"日本語.docx":              `attachment; filename="=?UTF-8?Q?=E6=97=A5=E6=9C=AC=E8=AA=9E.docx?="; filename*=UTF-8''%E6%97%A5%E6%9C%AC%E8%AA%9E.docx`,
		"x%y'z(1)#&+~^`|!$.txt": "attachment; filename=\"=?UTF-8?Q?x%y'z(1)#&+~^`|!$.txt?=\"; filename*=UTF-8''x%25y%27z%281%29#&+~^`|!$.txt",
		"tab\there.txt":         `attachment; filename="=?UTF-8?Q?tab=09here.txt?="; filename*=UTF-8''tab%09here.txt`,
		"é":                     `attachment; filename="=?UTF-8?Q?=C3=A9?="; filename*=UTF-8''%C3%A9`,
	}
	for name, want := range tests {
		if got := documentapi.ContentDisposition(name); got != want {
			t.Errorf("%q\n got %s\nwant %s", name, got, want)
		}
	}
}
