package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/flexdinesh/arto/internal/desktopnotify"
	"github.com/flexdinesh/arto/internal/localservice"
)

func runNotificationHelper(app installation, args []string) error {
	if len(args) != 1 {
		return errors.New("expected one notification helper operation")
	}
	op := args[0]
	switch op {
	case "permission", "request", "show", "clear":
	default:
		return errors.New("unknown notification helper operation")
	}
	guard, err := localservice.LockInstalledDesktop(app.identity)
	if err != nil {
		return err
	}
	if guard == nil {
		return errors.New("notification helper requires the installed Arto desktop")
	}
	defer guard.Close()

	var notice desktopnotify.Notice
	if op == "show" {
		notice, err = readNotificationNotice(os.Stdin)
		if err != nil {
			return err
		}
	}

	// The pool belongs to the thread that created it. Frameworks stay loaded
	// until this one-shot process exits, including after a callback times out.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := loadNotificationFramework("Foundation"); err != nil {
		return err
	}
	pool := notificationClass("NSAutoreleasePool").Send(objc.RegisterName("new"))
	defer pool.Send(objc.RegisterName("drain"))
	bundle := notificationClass("NSBundle").Send(objc.RegisterName("mainBundle"))
	if err := checkNotificationBundle(app, bundle); err != nil {
		return err
	}
	if err := loadNotificationFramework("UserNotifications"); err != nil {
		return err
	}
	center := notificationClass("UNUserNotificationCenter").Send(objc.RegisterName("currentNotificationCenter"))
	if center == 0 {
		return errors.New("macOS notification center is unavailable")
	}

	timeout := 4 * time.Second
	if op == "request" {
		timeout = 110 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	switch op {
	case "show":
		return showNotification(ctx, center, notice)
	case "clear":
		return clearPublishNotifications(ctx, center)
	case "request":
		if err := requestNotificationPermission(ctx, center); err != nil {
			return err
		}
	}
	permission, err := notificationPermission(ctx, center)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(os.Stdout, permission)
	return err
}

func checkNotificationBundle(app installation, bundle objc.ID) error {
	if notificationString(bundle.Send(objc.RegisterName("bundleIdentifier"))) != app.appID {
		return errors.New("notification helper bundle identifier does not match the installed Arto desktop")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	want, err := os.Stat(localservice.DesktopAppPath(home, app.identity))
	if err != nil {
		return err
	}
	path := notificationString(bundle.Send(objc.RegisterName("bundlePath")))
	got, err := os.Stat(path)
	if err != nil || !os.SameFile(got, want) {
		return errors.New("notification helper bundle path does not match the installed Arto desktop")
	}
	return nil
}

func readNotificationNotice(input io.Reader) (desktopnotify.Notice, error) {
	const maxInput = 4096
	var notice desktopnotify.Notice
	b, err := io.ReadAll(io.LimitReader(input, maxInput+1))
	if err != nil {
		return notice, fmt.Errorf("read notification: %w", err)
	}
	if len(b) > maxInput || json.Unmarshal(b, &notice) != nil ||
		!idPattern.MatchString(notice.ArtifactID) || strings.TrimSpace(notice.Title) == "" {
		return desktopnotify.Notice{}, errors.New("invalid notification payload")
	}
	return notice, nil
}

func loadNotificationFramework(name string) error {
	_, err := purego.Dlopen("/System/Library/Frameworks/"+name+".framework/"+name, purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		return fmt.Errorf("load %s: %w", name, err)
	}
	return nil
}

func notificationPermission(ctx context.Context, center objc.ID) (desktopnotify.Permission, error) {
	result := make(chan desktopnotify.Permission, 1)
	callback := objc.NewBlock(func(_ objc.Block, settings objc.ID) {
		permission := desktopnotify.Unavailable
		if settings != 0 {
			status := objc.Send[int](settings, objc.RegisterName("authorizationStatus"))
			permission = notificationAuthorizationStatus(status)
		}
		result <- permission
	})
	defer callback.Release()
	center.Send(objc.RegisterName("getNotificationSettingsWithCompletionHandler:"), callback)
	return waitForNotificationResult(ctx, result)
}

func notificationAuthorizationStatus(status int) desktopnotify.Permission {
	switch status {
	case 0: // UNAuthorizationStatusNotDetermined
		return desktopnotify.Prompt
	case 1: // UNAuthorizationStatusDenied
		return desktopnotify.Denied
	case 2, 3, 4: // Authorized, provisional, ephemeral
		return desktopnotify.Authorized
	default:
		return desktopnotify.Unavailable
	}
}

func requestNotificationPermission(ctx context.Context, center objc.ID) error {
	const authorizationOptionAlert = 1 << 2
	result := make(chan error, 1)
	callback := objc.NewBlock(func(_ objc.Block, _ bool, err objc.ID) {
		result <- notificationNativeError(err)
	})
	defer callback.Release()
	center.Send(objc.RegisterName("requestAuthorizationWithOptions:completionHandler:"), uint(authorizationOptionAlert), callback)
	nativeErr, err := waitForNotificationResult(ctx, result)
	return errors.Join(nativeErr, err)
}

func showNotification(ctx context.Context, center objc.ID, notice desktopnotify.Notice) error {
	content := notificationClass("UNMutableNotificationContent").Send(objc.RegisterName("new"))
	defer content.Send(objc.RegisterName("release"))
	content.Send(objc.RegisterName("setTitle:"), notificationNSString("Artifact published"))
	content.Send(objc.RegisterName("setBody:"), notificationNSString(notice.Title))
	request := notificationClass("UNNotificationRequest").Send(objc.RegisterName("requestWithIdentifier:content:trigger:"),
		notificationNSString(publishNotificationPrefix+notice.ArtifactID), content, objc.ID(0))
	result := make(chan error, 1)
	callback := objc.NewBlock(func(_ objc.Block, err objc.ID) {
		result <- notificationNativeError(err)
	})
	defer callback.Release()
	center.Send(objc.RegisterName("addNotificationRequest:withCompletionHandler:"), request, callback)
	nativeErr, err := waitForNotificationResult(ctx, result)
	return errors.Join(nativeErr, err)
}

func clearPublishNotifications(ctx context.Context, center objc.ID) error {
	for {
		pending, err := publishNotificationIDs(ctx, center, false)
		if err != nil {
			return err
		}
		removePublishNotifications(center, "removePendingNotificationRequestsWithIdentifiers:", pending)
		delivered, err := publishNotificationIDs(ctx, center, true)
		if err != nil {
			return err
		}
		removePublishNotifications(center, "removeDeliveredNotificationsWithIdentifiers:", delivered)
		if len(pending)+len(delivered) == 0 {
			return nil
		}
		// Removal is asynchronous and has no completion callback. Confirm it
		// before this process exits, including requests delivered during removal.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func publishNotificationIDs(ctx context.Context, center objc.ID, delivered bool) ([]string, error) {
	result := make(chan []string, 1)
	callback := objc.NewBlock(func(_ objc.Block, entries objc.ID) {
		var ids []string
		count := objc.Send[uint](entries, objc.RegisterName("count"))
		at := objc.RegisterName("objectAtIndex:")
		for i := range count {
			request := entries.Send(at, i)
			if delivered {
				request = request.Send(objc.RegisterName("request"))
			}
			id := notificationString(request.Send(objc.RegisterName("identifier")))
			if _, found := strings.CutPrefix(id, publishNotificationPrefix); found {
				ids = append(ids, id)
			}
		}
		result <- ids
	})
	defer callback.Release()
	selector := "getPendingNotificationRequestsWithCompletionHandler:"
	if delivered {
		selector = "getDeliveredNotificationsWithCompletionHandler:"
	}
	center.Send(objc.RegisterName(selector), callback)
	return waitForNotificationResult(ctx, result)
}

func removePublishNotifications(center objc.ID, selector string, ids []string) {
	if len(ids) == 0 {
		return
	}
	array := notificationClass("NSMutableArray").Send(objc.RegisterName("arrayWithCapacity:"), uint(len(ids)))
	add := objc.RegisterName("addObject:")
	for _, id := range ids {
		array.Send(add, notificationNSString(id))
	}
	center.Send(objc.RegisterName(selector), array)
}

func waitForNotificationResult[T any](ctx context.Context, result <-chan T) (T, error) {
	select {
	case value := <-result:
		return value, nil
	case <-ctx.Done():
		var zero T
		return zero, ctx.Err()
	}
}

func notificationClass(name string) objc.ID {
	return objc.ID(objc.GetClass(name))
}

func notificationNSString(value string) objc.ID {
	const utf8Encoding = 4
	str := notificationClass("NSString").Send(objc.RegisterName("alloc"))
	str = str.Send(objc.RegisterName("initWithBytes:length:encoding:"), []byte(value), uint(len(value)), uint(utf8Encoding))
	return str.Send(objc.RegisterName("autorelease"))
}

func notificationString(str objc.ID) string {
	return objc.Send[string](str, objc.RegisterName("UTF8String"))
}

func notificationNativeError(err objc.ID) error {
	if err == 0 {
		return nil
	}
	domain := notificationString(err.Send(objc.RegisterName("domain")))
	code := objc.Send[int](err, objc.RegisterName("code"))
	return fmt.Errorf("macOS notification center error (%s %d)", domain, code)
}
